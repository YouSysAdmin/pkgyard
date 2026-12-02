package publish

import (
	"context"
	"errors"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// SupersededGrace is how long a superseded index file is served after its index was replaced.
const SupersededGrace = 10 * time.Minute

// gcBatch is how many hashes one reference check asks about.
const gcBatch = 500

// CollectGarbage deletes the blobs no package and no index file names, stored before cutoff, and what a Put cut
// short left behind. The sweep's cutoff is retention.blob_grace ago. It answers how many blobs and bytes went. Any number of
// servers may run it at once.
func CollectGarbage(ctx context.Context, rt *env.Runtime, cutoff time.Time) (int, int64, error) {
	if t, ok := rt.Blob.(blob.Tidier); ok {
		if err := t.Tidy(cutoff); err != nil {
			rt.Log.Warn("tidying the blob store", "err", err)
		}
	}

	var deleted int
	var freed int64
	batch := make([]blob.Info, 0, gcBatch)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}

		hashes := make([]string, len(batch))
		for i, b := range batch {
			hashes[i] = b.Hash
		}

		named, err := rt.Store.Publish.Referenced(ctx, hashes)
		if err != nil {
			return err
		}

		for _, b := range batch {
			if named[b.Hash] {
				continue
			}

			// A Put of the same bytes since the listing refreshed the blob, its row may not be written yet.
			info, err := rt.Blob.Stat(ctx, b.Hash)
			if errors.Is(err, blob.ErrNotFound) {
				continue
			}

			if err != nil {
				return err
			}

			if info.ModTime.After(cutoff) {
				continue
			}

			if err := rt.Blob.Delete(ctx, b.Hash); err != nil {
				return err
			}

			deleted++
			freed += b.Size
		}

		batch = batch[:0]

		return nil
	}

	err := rt.Blob.List(ctx, func(b blob.Info) error {
		if b.ModTime.After(cutoff) {
			return nil
		}

		batch = append(batch, b)
		if len(batch) < gcBatch {
			return nil
		}

		return flush()
	})
	if err == nil {
		err = flush()
	}

	return deleted, freed, err
}
