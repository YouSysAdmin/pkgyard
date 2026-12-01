package servercli

import (
	"context"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
)

// sweepEvery is how often the sweep runs.
const sweepEvery = 10 * time.Minute

// sweep applies the retention settings and drops superseded index files once at start and then every sweepEvery,
// and collects the blobs no row names at start and then every retention.blob_collect, until ctx ends. Every server
// runs it, each step is safe to run twice.
func sweep(ctx context.Context, rt *env.Runtime) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()

	var collected time.Time
	for {
		blobs := time.Since(collected) >= rt.Config.Retention.BlobCollect
		if blobs {
			collected = time.Now()
		}

		sweepOnce(ctx, rt, blobs)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sweepOnce(ctx context.Context, rt *env.Runtime, blobs bool) {
	now := time.Now().UTC()
	r := rt.Config.Retention
	report := func(what string, n int, err error) {
		switch {
		case err != nil:
			rt.Log.Warn("sweep "+what, "err", err)
		case n > 0:
			rt.Log.Info("sweep "+what, "deleted", n)
		}
	}

	if r.Sessions > 0 {
		n, err := rt.Store.Session.DeleteExpired(ctx, now.Add(-r.Sessions))
		report("sessions", n, err)
	}

	if r.Audit > 0 {
		n, err := rt.Store.Audit.DeleteOlder(ctx, now.Add(-r.Audit))
		report("audit", n, err)
	}

	if r.WebhookDeliveries > 0 {
		n, err := rt.Store.Webhook.DeleteDeliveriesOlder(ctx, now.Add(-r.WebhookDeliveries))
		report("webhook deliveries", n, err)
	}

	if m := rt.Config.Mirror; m.UnusedAfter > 0 || m.MaxCacheSize > 0 {
		var unusedBefore time.Time
		if m.UnusedAfter > 0 {
			unusedBefore = now.Add(-m.UnusedAfter)
		}

		n, err := rt.Store.Mirror.Evict(ctx, unusedBefore, m.MaxCacheSize)
		report("mirror cache", n, err)
	}

	n, err := rt.Store.Publish.DropSuperseded(ctx, now.Add(-publish.SupersededGrace))
	report("superseded index files", n, err)

	// An upload left a day is dropped, a blob pushed a day ago that no manifest names is unlinked, its bytes then
	// collected with the rest.
	n, err = rt.Store.OCI.DropUploads(ctx, now.Add(-24*time.Hour))
	report("oci uploads", n, err)

	n, err = oci.Retain(ctx, rt, now)
	report("oci retention", n, err)

	n, err = rt.Store.OCI.UnlinkUnused(ctx, now.Add(-24*time.Hour))
	report("oci blobs", n, err)

	if !blobs {
		return
	}

	deleted, freed, err := publish.CollectGarbage(ctx, rt, now.Add(-rt.Config.Retention.BlobGrace))
	if err != nil {
		rt.Log.Warn("sweep blobs", "err", err)
	} else if deleted > 0 {
		rt.Log.Info("sweep blobs", "deleted", deleted, "bytes", freed)
	}
}
