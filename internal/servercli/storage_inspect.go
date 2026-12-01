package servercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/digest"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
)

// whichLimit bounds the rows a hash prefix may match.
const whichLimit = 1000

// shownMissing is how many missing blobs a check names one by one.
const shownMissing = 50

// storage which names the rows behind a blob, by its hash, a prefix of it, or its key in the store.
func newStorageWhichCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "which <hash|key>",
		Short: "Show what a blob is: the packages, indexes, cached files or images that name it",
		Long: `Take a blob's hash, a prefix of 8 characters or more, or its key in the store
(an s3:// URL, a file path) and print where it is stored and every row that names
it. A blob nothing names is one the collection deletes once retention.blob_grace
has passed.`,
		Example: "  pkgyard-server storage which 3f9a0c1b\n  pkgyard-server storage which s3://bucket/pkgyard/3f/3f9a0c1b...",
		Args:    usage.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hash, err := hashArg(args[0])
			if err != nil {
				return err
			}

			rt, err := openRuntime(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			return which(cmd.Context(), cmd.OutOrStdout(), rt, hash)
		},
	}
}

// hashArg reads a hash, a prefix of one or a store key down to its hash.
func hashArg(s string) (string, error) {
	h := strings.ToLower(strings.TrimPrefix(path.Base(strings.TrimSpace(s)), "sha256:"))
	if len(h) < 8 || len(h) > 64 || strings.Trim(h, "0123456789abcdef") != "" {
		return "", usage.Errorf("%s is not a sha256 hash, a prefix of 8 characters or more, or a store key", s)
	}

	return h, nil
}

func which(ctx context.Context, out io.Writer, rt *env.Runtime, hash string) error {
	refs, err := rt.Store.Publish.BlobRefs(ctx, store.BlobFilter{Hash: hash}, whichLimit)
	if err != nil {
		return err
	}

	byHash := map[string][]store.BlobRef{}
	var order []string
	for _, r := range refs {
		if _, ok := byHash[r.Hash]; !ok {
			order = append(order, r.Hash)
		}

		byHash[r.Hash] = append(byHash[r.Hash], r)
	}

	// A whole hash no row names may still be stored, waiting for the collection.
	if len(order) == 0 && digest.Valid(hash) {
		order = append(order, hash)
	}

	if len(order) == 0 {
		return fmt.Errorf("no row names a blob starting with %s", hash)
	}

	for i, h := range order {
		if i > 0 {
			_, _ = fmt.Fprintln(out)
		}

		_, _ = fmt.Fprintln(out, h)
		info, err := rt.Blob.Stat(ctx, h)
		switch {
		case errors.Is(err, blob.ErrNotFound):
			_, _ = fmt.Fprintf(out, "  stored   no, missing from %s\n", rt.Blob.Locate(h))
		case err != nil:
			return err
		default:
			_, _ = fmt.Fprintf(out, "  stored   %s, %s, %s\n", rt.Blob.Locate(h), text.Bytes(info.Size),
				info.ModTime.UTC().Format(time.RFC3339))
		}

		if len(byHash[h]) == 0 {
			_, _ = fmt.Fprintf(out, "  named    by nothing, collected once older than %s\n",
				usage.ShortDuration(rt.Config.Retention.BlobGrace))

			continue
		}

		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		for _, r := range byHash[h] {
			_, _ = fmt.Fprintf(w, "  %s\t%s/%s\t%s\t%s\n", r.Kind, r.Project, r.Repo, r.Format, dash(r.Path))
		}

		_ = w.Flush()
	}

	if len(refs) == whichLimit {
		_, _ = fmt.Fprintf(out, "\nthe first %d rows, give a longer prefix\n", whichLimit)
	}

	return nil
}

// storage ls lists the blobs the rows of a project or a repository name.
func newStorageLsCmd() *cobra.Command {
	var format string
	var limit int
	cmd := &cobra.Command{
		Use:   "ls [<project>[/<repo>]]",
		Short: "List the blobs of a project or a repository with what names them",
		Long: `List the rows that name blobs, packages, index files, a mirror's cached files and
images, of every repository, of a project, or of one repository. The hash is
cut to 12 characters, storage which takes it.`,
		Example: "  pkgyard-server storage ls acme/stable\n  pkgyard-server storage ls acme --format rpm",
		Args:    usage.Args(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := blobFilter(args)
			if err != nil {
				return err
			}

			f.Format = format
			rt, err := openStore(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			refs, err := rt.Store.Publish.BlobRefs(cmd.Context(), f, limit)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "REPOSITORY\tKIND\tFORMAT\tSIZE\tHASH\tPATH")
			for _, r := range refs {
				size := "-"
				if r.Size >= 0 {
					size = text.Bytes(r.Size)
				}

				_, _ = fmt.Fprintf(w, "%s/%s\t%s\t%s\t%s\t%s\t%s\n", r.Project, r.Repo, r.Kind, r.Format, size,
					text.ShortHash(r.Hash), dash(r.Path))
			}

			_ = w.Flush()

			if len(refs) == limit {
				_, _ = fmt.Fprintf(out, "the first %d rows, --limit shows more\n", limit)
			}

			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "", "only this format: apt, rpm, arch, apk, npm, gem, pypi, oci")
	cmd.Flags().IntVar(&limit, "limit", 1000, "rows at most")

	return cmd
}

// storage du sums the blobs per repository.
func newStorageDuCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "du [<project>[/<repo>]]",
		Short: "Show the blobs and bytes each repository names",
		Long: `Sum the distinct blobs each repository names and their bytes. A blob several
repositories share counts in each, the total counts it once, as it is stored.
The sizes are the database's, storage check compares them with the store.`,
		Args: usage.Args(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := blobFilter(args)
			if err != nil {
				return err
			}

			rt, err := openStore(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			per, total, err := rt.Store.Publish.BlobUsage(cmd.Context(), f)
			if err != nil {
				return err
			}

			var sum int64
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "REPOSITORY\tBLOBS\tSIZE")
			for _, u := range per {
				sum += u.Bytes
				_, _ = fmt.Fprintf(w, "%s/%s\t%d\t%s\n", u.Project, u.Repo, u.Blobs, text.Bytes(u.Bytes))
			}

			_, _ = fmt.Fprintf(w, "total, each blob once\t%d\t%s\n", total.Blobs, text.Bytes(total.Bytes))
			_ = w.Flush()

			if shared := sum - total.Bytes; shared > 0 {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s saved by blobs repositories share\n", text.Bytes(shared))
			}

			return nil
		},
	}

	return cmd
}

// blobFilter reads the optional project or project/repo argument.
func blobFilter(args []string) (store.BlobFilter, error) {
	if len(args) == 0 {
		return store.BlobFilter{}, nil
	}

	project, repo, _ := strings.Cut(args[0], "/")
	if project == "" || strings.Contains(repo, "/") {
		return store.BlobFilter{}, usage.Errorf("%s is not project or project/repo", args[0])
	}

	return store.BlobFilter{Project: project, Repo: repo}, nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

// storage check compares the store with the database.
func newStorageCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Find the blobs the database names that the store lacks, and those nothing names",
		Long: `Read the store's listing once, as the hourly collection does, and the hashes the
database names once, both in hash order, and compare them: a blob named but not
stored (a package or an index that fails to download), one stored with another
size than the rows say (a damaged copy), and one stored that nothing names (the
collection deletes it once retention.blob_grace has passed). It changes nothing,
and may run while the server serves.

Exits 1 when a blob is missing or damaged.`,
		Args: usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rt, err := openRuntime(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			out := cmd.OutOrStdout()
			res, err := checkBlobs(cmd.Context(), rt, time.Now().Add(-rt.Config.Retention.BlobGrace))
			if err != nil {
				return err
			}

			_, _ = fmt.Fprintf(out, "stored   %d blobs, %s\n", res.stored, text.Bytes(res.storedBytes))
			_, _ = fmt.Fprintf(out, "named    %d blobs\n", res.named)
			_, _ = fmt.Fprintf(out, "unnamed  %d blobs, %s, %d of them older than %s, the next collection deletes those\n",
				res.orphans, text.Bytes(res.orphanBytes), res.oldOrphans, usage.ShortDuration(rt.Config.Retention.BlobGrace))
			_, _ = fmt.Fprintf(out, "missing  %d\n", len(res.missing))
			_, _ = fmt.Fprintf(out, "damaged  %d\n", len(res.damaged))

			for i, h := range res.missing {
				if i == shownMissing {
					_, _ = fmt.Fprintf(out, "\n... and %d more missing\n", len(res.missing)-shownMissing)

					break
				}

				_, _ = fmt.Fprintln(out)
				if err := which(cmd.Context(), out, rt, h); err != nil {
					return err
				}
			}

			for _, d := range res.damaged {
				_, _ = fmt.Fprintf(out, "\n%s stored with %d bytes, the rows say %s\n", d.hash, d.stored, d.want)
			}

			if len(res.missing) > 0 || len(res.damaged) > 0 {
				return &usage.Reported{Err: errors.New("the store lacks blobs the database names")}
			}

			return nil
		},
	}
}

type damagedBlob struct {
	hash   string
	stored int64
	want   string
}

type checkResult struct {
	stored, named, orphans, oldOrphans int
	storedBytes, orphanBytes           int64
	missing                            []string
	damaged                            []damagedBlob
}

// errOutOfOrder stops a check whose sides are not in the same order, which would report every blob.
var errOutOfOrder = errors.New("the listing is not in hash order, the comparison would be wrong")

// checkBlobs merges the store's listing with the database's hashes, both in byte order, so neither is held in
// memory. A blob missing from the listing is looked up again, a Put that landed behind the listing is not missing.
func checkBlobs(ctx context.Context, rt *env.Runtime, cutoff time.Time) (*checkResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	named := make(chan store.NamedBlob, 1024)
	failed := make(chan error, 1)
	go func() {
		defer close(named)

		last := ""
		failed <- rt.Store.Publish.EachNamed(ctx, func(b store.NamedBlob) error {
			if b.Hash < last {
				return errOutOfOrder
			}

			last = b.Hash
			select {
			case named <- b:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()

	res := &checkResult{}
	next, more := <-named
	missing := func(b store.NamedBlob) error {
		res.named++
		if _, err := rt.Blob.Stat(ctx, b.Hash); errors.Is(err, blob.ErrNotFound) {
			res.missing = append(res.missing, b.Hash)
		} else if err != nil {
			return err
		}

		return nil
	}

	last := ""
	err := rt.Blob.List(ctx, func(info blob.Info) error {
		if info.Hash < last {
			return errOutOfOrder
		}

		last = info.Hash
		res.stored++
		res.storedBytes += info.Size

		for more && next.Hash < info.Hash {
			if err := missing(next); err != nil {
				return err
			}

			next, more = <-named
		}

		if more && next.Hash == info.Hash {
			res.named++
			if next.MinSize >= 0 && (next.MinSize != info.Size || next.MaxSize != info.Size) {
				want := fmt.Sprint(next.MinSize)
				if next.MaxSize != next.MinSize {
					want = fmt.Sprintf("%d to %d", next.MinSize, next.MaxSize)
				}

				res.damaged = append(res.damaged, damagedBlob{hash: info.Hash, stored: info.Size, want: want})
			}

			next, more = <-named

			return nil
		}

		res.orphans++
		res.orphanBytes += info.Size
		if info.ModTime.Before(cutoff) {
			res.oldOrphans++
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	for more {
		if err := missing(next); err != nil {
			return nil, err
		}

		next, more = <-named
	}

	if err := <-failed; err != nil {
		return nil, err
	}

	return res, nil
}
