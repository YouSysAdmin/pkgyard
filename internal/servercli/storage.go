package servercli

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// copyWorkers is how many blobs a migration copies at once, S3 answers each object in its own round trip.
const copyWorkers = 8

func newStorageCmd() *cobra.Command {
	cmd := usage.Parent("storage", "Manage the blob store")
	cmd.AddCommand(newStorageMigrateCmd(), newStorageWhichCmd(), newStorageLsCmd(), newStorageDuCmd(), newStorageCheckCmd())

	return cmd
}

// storage migrate copies every blob of the configured backend into the other one the same storage section
// describes. Blobs are content addressed, so a copy is checked by its hash, one already there is skipped and the
// command may run again while the server serves: a second run after stopping it copies what came meanwhile.
func newStorageMigrateCmd() *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Copy every blob from the configured storage backend to the other one",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configPath, _ := cmd.Flags().GetString("config")
			cfg, err := env.Load(configPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			from := cfg.Storage.Backend
			switch {
			case to != "fs" && to != "s3":
				return usage.Errorf("--to must be fs or s3")
			case to == from:
				return usage.Errorf("storage.backend is already %s, --to names the backend to copy into", to)
			case to == "s3" && cfg.Storage.S3.Bucket == "":
				return usage.Errorf("storage.s3.bucket is required to copy into s3")
			}

			src, err := openBlobs(cmd.Context(), cfg.Storage, from)
			if err != nil {
				return fmt.Errorf("source %s: %w", from, err)
			}

			dst, err := openBlobs(cmd.Context(), cfg.Storage, to)
			if err != nil {
				return fmt.Errorf("target %s: %w", to, err)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "copying blobs from %s to %s\n", from, to)

			res, err := migrateBlobs(cmd.Context(), src, dst, func(hash string, err error) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s: %v\n", hash, err)
			})

			_, _ = fmt.Fprintf(out, "%d copied (%.1f MiB), %d already there, %d failed\n",
				res.copied, float64(res.bytes)/(1<<20), res.skipped, res.failed)

			if err != nil {
				return err
			}

			if res.failed > 0 {
				return fmt.Errorf("%d blobs not copied, run the command again", res.failed)
			}

			_, _ = fmt.Fprintf(out, "set storage.backend to %s and restart the server\n", to)

			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "backend to copy into, fs or s3")

	return cmd
}

// openBlobs builds the store of one backend from the storage section.
func openBlobs(ctx context.Context, cfg env.StorageConfig, backend string) (blob.Store, error) {
	if backend != "s3" {
		return blob.NewFS(cfg.FSPath)
	}

	s3 := cfg.S3

	return blob.NewS3(ctx, blob.S3Config{
		Bucket: s3.Bucket, Prefix: s3.Prefix, Region: s3.Region, Endpoint: s3.Endpoint, PathStyle: s3.PathStyle,
		AccessKeyID: s3.AccessKeyID, SecretAccessKey: s3.SecretAccessKey, SessionToken: s3.SessionToken,
	})
}

type migrateResult struct {
	copied, skipped, failed int
	bytes                   int64
}

// migrateBlobs copies what src holds and dst lacks, a blob of another size in dst included (a cut copy). A blob
// that fails is reported to failed and the rest go on, an error is a listing that could not finish.
func migrateBlobs(ctx context.Context, src, dst blob.Store, failed func(hash string, err error)) (migrateResult, error) {
	var copied, skipped, bad atomic.Int64
	var size atomic.Int64
	var mu sync.Mutex
	var wg sync.WaitGroup

	work := make(chan blob.Info)
	for range copyWorkers {
		wg.Go(func() {
			for b := range work {
				done, err := copyBlob(ctx, src, dst, b)
				switch {
				case err != nil:
					bad.Add(1)
					mu.Lock()
					failed(b.Hash, err)
					mu.Unlock()
				case done:
					copied.Add(1)
					size.Add(b.Size)
				default:
					skipped.Add(1)
				}
			}
		})
	}

	err := src.List(ctx, func(b blob.Info) error {
		select {
		case work <- b:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	close(work)
	wg.Wait()

	return migrateResult{copied: int(copied.Load()), skipped: int(skipped.Load()), failed: int(bad.Load()), bytes: size.Load()}, err
}

// copyBlob copies one blob unless dst holds it whole, and checks the bytes stored are the ones named.
func copyBlob(ctx context.Context, src, dst blob.Store, b blob.Info) (bool, error) {
	have, err := dst.Stat(ctx, b.Hash)
	if err == nil && have.Size == b.Size {
		return false, nil
	}

	if err != nil && !errors.Is(err, blob.ErrNotFound) {
		return false, err
	}

	rc, _, err := src.Open(ctx, b.Hash)
	if err != nil {
		return false, err
	}

	defer func() { _ = rc.Close() }()

	hash, _, err := dst.Put(ctx, rc)
	if err != nil {
		return false, err
	}

	if hash != b.Hash {
		return false, fmt.Errorf("the source bytes hash to %s, the blob is damaged", hash)
	}

	return true, nil
}
