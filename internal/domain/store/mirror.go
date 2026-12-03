package store

import (
	"context"
	"time"

	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// MirrorStore persists the repositories' upstreams and what was fetched from them.
type MirrorStore interface {
	// Upstreams lists a repository's upstreams by format.
	Upstreams(ctx context.Context, repoID string) ([]*mirrormodel.Upstream, error)

	// Upstream reads the upstream of a repository's format, (nil, nil) for none.
	Upstream(ctx context.Context, repoID, format string) (*mirrormodel.Upstream, error)

	// SetUpstream stores a format's upstream. Another URL than it had drops the format's cache, it was another's.
	SetUpstream(ctx context.Context, u *mirrormodel.Upstream) error

	// DeleteUpstream removes a format's upstream with its cache.
	DeleteUpstream(ctx context.Context, repoID, format string) error

	// Entry reads what was fetched for a path, (nil, nil) for nothing.
	Entry(ctx context.Context, repoID, format, path string) (*mirrormodel.Entry, error)

	// Entries reads what was fetched under a path prefix, the files the upstream had, every one for "".
	Entries(ctx context.Context, repoID, format, prefix string) ([]*mirrormodel.Entry, error)

	// IndexEntries reads the files fetched whose path ends in one of suffixes, the indexes a listing is read from.
	IndexEntries(ctx context.Context, repoID, format string, suffixes []string) ([]*mirrormodel.Entry, error)

	// CachedPaths answers which of paths the mirror keeps.
	CachedPaths(ctx context.Context, repoID, format string, paths []string) (map[string]bool, error)

	// CacheKeys reads the path and immutable flag of every file of a format cached, their path holding q when it is
	// not empty, of kind packages or indexes when it is not empty.
	CacheKeys(ctx context.Context, repoID, format, q, kind string) ([]*mirrormodel.Entry, error)

	// CacheEntries reads the files of a format cached at paths.
	CacheEntries(ctx context.Context, repoID, format string, paths []string) ([]*mirrormodel.Entry, error)

	// DropEntries drops what was fetched for paths and under prefixes, a prefix ending in a slash. It answers how
	// many it dropped, the next request for one fetches it again.
	DropEntries(ctx context.Context, repoID, format string, paths, prefixes []string) (int, error)

	// Pin marks paths as fetched ahead, kept whatever eviction says, and Unpin those under prefixes no more.
	Pin(ctx context.Context, repoID, format string, paths []string) error
	Unpin(ctx context.Context, repoID, format string, prefixes []string) error

	// PutEntry stores what was fetched for a path from the upstream at url, in place of what it had, nothing when
	// the repository's upstream is no longer at url. An empty url stores it whatever the upstream.
	PutEntry(ctx context.Context, e *mirrormodel.Entry, url string) error

	// Touch records that a path was asked for at, when it was last recorded before then by more than an hour.
	Touch(ctx context.Context, repoID, format, path string, at time.Time) error

	// Refresh reads what a mirror keeps fresh, nil for nothing.
	Refresh(ctx context.Context, repoID string) (*mirrormodel.Refresh, error)

	// SetRefresh stores what a mirror keeps fresh, due now.
	SetRefresh(ctx context.Context, r *mirrormodel.Refresh) error

	// DeleteRefresh stops keeping a mirror fresh, false when it was not.
	DeleteRefresh(ctx context.Context, repoID string) (bool, error)

	// RunRefreshNow makes a mirror's refresh due now, false when it has none.
	RunRefreshNow(ctx context.Context, repoID string) (bool, error)

	// ClaimRefreshes claims at most limit due refreshes until lease runs out.
	ClaimRefreshes(ctx context.Context, lease time.Duration, limit int) ([]*mirrormodel.Refresh, error)

	// FinishRefresh records a run, releases it and makes it due again after its interval.
	FinishRefresh(ctx context.Context, repoID string, at time.Time, runErr string, fetched int) error

	// Stats is how much each format of a repository has cached.
	Stats(ctx context.Context, repoID string) ([]mirrormodel.Stats, error)

	// Evict drops the entries nobody asked for since unusedBefore (zero for none), then the least recently asked for
	// until every cache together holds maxBytes at most (0 for no cap), pinned ones never. It answers how many it
	// dropped.
	Evict(ctx context.Context, unusedBefore time.Time, maxBytes int64) (int, error)
}
