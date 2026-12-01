package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// conflictExists is the code of an upload refused because the package is already in its place, see the server's
// pkg.ConflictExists.
const conflictExists = "exists"

// waitEvery is how often push --wait asks whether the index is published.
const waitEvery = time.Second

func newPushCmd() *cobra.Command {
	var f remoteFlags
	var dist, component, format string
	var skipExisting, wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "push <repo> <file>...",
		Short: "Upload package files to a repository",
		Long: `Upload one or more package files of any format: .deb, .rpm, pacman and .apk
packages, each told by its content (--format names it). --dist and
--component say where they go, as each format names them: an apt suite and
component (main when none is given), an rpm release, an apk branch and
repository (main when none is given). pacman takes neither and passes over
--dist, so one push carries pacman packages beside those of one other format.

A version
already in its place is refused, exit 3, or skipped with --skip-existing, so
a pipeline run again passes. Another file at the same path is refused either
way. With --wait push returns once the index holding the files is published,
exit 5 when it fails to publish or --timeout passes first.

In CI, PKGYARD_SERVER and PKGYARD_TOKEN, an access token with the write
permission, are all it needs.

Exit status: 0 done, 1 failed, 2 usage, 3 already there, 4 not allowed,
5 not published.`,
		Example: `  pkgyard push app --dist bookworm dist/*.deb
  pkgyard push app --dist el9 --skip-existing --wait dist/*.rpm dist/*.pkg.tar.zst
  pkgyard push app --dist v3.20 --component community dist/*.apk`,
		Args: usage.Args(cobra.MinimumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			repo, files := args[0], args[1:]
			for _, file := range files {
				if st, err := os.Stat(file); err != nil || st.IsDir() {
					return usage.Errorf("%s is no file", file)
				}
			}

			path := apiclient.Query(repoPath(repo)+"/packages", "dist", dist, "component", component, "format", format)
			var pushed []*repomodel.Package
			for _, file := range files {
				p, err := pushFile(cmd.Context(), c, path, file)
				if apiErr, ok := errors.AsType[*apiclient.APIError](err); ok && skipExisting && apiErr.Code == conflictExists {
					printLine(cmd.ErrOrStderr(), "%s: %s, skipped\n", filepath.Base(file), apiErr.Message)

					continue
				}

				if err != nil {
					return fmt.Errorf("%s: %w", filepath.Base(file), err)
				}

				pushed = append(pushed, p)
				if f.asJSON {
					if err := printJSON(cmd.OutOrStdout(), p); err != nil {
						return err
					}

					continue
				}

				printLine(cmd.OutOrStdout(), "%s %s %s -> %s/%s\n", p.Name, p.Version, p.Arch, p.Format, p.Path)
			}

			if !wait || len(pushed) == 0 {
				return nil
			}

			dists := []string{}
			for _, p := range pushed {
				if d := p.Format + "/" + p.Dist; !slices.Contains(dists, d) {
					dists = append(dists, d)
				}
			}

			return waitPublished(cmd.Context(), c, repo, dists, timeout, cmd.ErrOrStderr())
		},
	}
	f.bind(cmd)
	cmd.Flags().StringVar(&dist, "dist", "", "where the files go: suite, release or branch")
	cmd.Flags().StringVar(&component, "component", "", "component or apk repository, main when none is given")
	cmd.Flags().StringVar(&format, "format", "", "apt, rpm, arch or apk, told from each file when not given")
	cmd.Flags().BoolVar(&skipExisting, "skip-existing", false, "pass over a version already in its place instead of failing")
	cmd.Flags().BoolVar(&wait, "wait", false, "return once the index holding the files is published")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "how long --wait waits")

	return cmd
}

func pushFile(ctx context.Context, c *apiclient.Client, path, file string) (*repomodel.Package, error) {
	fh, err := os.Open(file)
	if err != nil {
		return nil, err
	}

	defer func() { _ = fh.Close() }()

	var out struct {
		Package *repomodel.Package `json:"package"`
	}
	if err := c.DoRaw(ctx, "POST", path, fh, "application/octet-stream", &out); err != nil {
		return nil, err
	}

	return out.Package, nil
}

// waitPublished asks until no dist of dists, each format/dist, waits to be published, failing at once on one whose
// publish failed.
func waitPublished(ctx context.Context, c *apiclient.Client, repo string, dists []string, timeout time.Duration, log io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		var info repoInfo
		if err := c.Do(ctx, "GET", repoPath(repo), nil, &info); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("%w: not published within %s", ErrPublish, timeout)
			}

			return err
		}

		waiting := []string{}
		for _, p := range info.Pending {
			if !slices.Contains(dists, p.Format+"/"+p.Dist) {
				continue
			}

			if p.LastError != "" {
				return fmt.Errorf("%w: %s failed: %s", ErrPublish, placeName(p.Format, p.Dist), p.LastError)
			}

			waiting = append(waiting, placeName(p.Format, p.Dist))
		}

		if len(waiting) == 0 {
			printLine(log, "published\n")

			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %s not published within %s", ErrPublish, strings.Join(waiting, ", "), timeout)
		case <-time.After(waitEvery):
		}
	}
}

func placeName(format, dist string) string {
	if dist == "" {
		return format
	}

	return format + " " + dist
}
