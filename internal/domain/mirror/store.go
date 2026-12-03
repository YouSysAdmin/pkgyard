package mirror

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// Store persists upstreams and their caches.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// CachedPackage is true for an upstream_cache row c that holds a package, one version of it, as PackageOf reads it: no
// index, no file beside a package (a quick gemspec, a PEP 658 metadata, a signature), an OCI image's tag alone.
const CachedPackage = `c.status = 200 AND (
	(c.format = 'gem' AND c.path LIKE 'gems/%')
	OR (c.format = 'npm' AND c.path LIKE 'tarball/%')
	OR (c.format = 'pypi' AND c.path LIKE 'files/%' AND c.path NOT LIKE '%.metadata')
	OR (c.format = 'apt' AND (c.path LIKE '%.deb' OR c.path LIKE '%.udeb'))
	OR (c.format = 'rpm' AND c.path LIKE '%.rpm')
	OR (c.format = 'arch' AND c.path LIKE '%.pkg.tar.%' AND c.path NOT LIKE '%.sig')
	OR (c.format = 'apk' AND c.path LIKE '%.apk')
	OR (c.format = 'oci' AND c.path LIKE 'manifests/%' AND c.path NOT LIKE '%/sha256:%'))`

// touchEvery is how stale last_access_at may grow before a read writes it again, so a busy file is not a write per
// request.
const touchEvery = time.Hour

func scanUpstream(row database.Scanner) (*mirrormodel.Upstream, error) {
	u := &mirrormodel.Upstream{}
	var ttl int
	if err := row.Scan(&u.RepoID, &u.Format, &u.URL, &ttl, database.JSON(&u.Private), &u.Proxy, &u.Username,
		&u.Password, &u.Key, &u.Resign, &u.CreatedAt); err != nil {
		return nil, err
	}

	u.HasPassword = u.Password != ""

	u.MetadataTTL = time.Duration(ttl) * time.Second
	if u.Private == nil {
		u.Private = []string{}
	}

	return u, nil
}

const upstreamSelect = `SELECT repo_id, format, url, metadata_ttl, private, proxy, username, password,
	upstream_key, resign, created_at FROM repo_upstreams`

// Upstreams lists a repository's upstreams.
func (s *Store) Upstreams(ctx context.Context, repoID string) ([]*mirrormodel.Upstream, error) {
	return database.List(ctx, s.Reader(true), scanUpstream, upstreamSelect+` WHERE repo_id = ? ORDER BY format`, repoID)
}

// Upstream reads one format's upstream.
func (s *Store) Upstream(ctx context.Context, repoID, format string) (*mirrormodel.Upstream, error) {
	return database.One(s.QueryRow(ctx, upstreamSelect+` WHERE repo_id = ? AND format = ?`, repoID, format),
		scanUpstream)
}

// SetUpstream stores a format's upstream, dropping its cache when the URL changes.
func (s *Store) SetUpstream(ctx context.Context, u *mirrormodel.Upstream) error {
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		// The row is locked first, a PutEntry of a fetch from the old URL waits for the change and stores nothing.
		if err := lockUpstream(ctx, tx, u.RepoID, u.Format); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			DELETE FROM upstream_cache c
			USING repo_upstreams u
			WHERE u.repo_id = c.repo_id
				AND u.format = c.format
				AND c.repo_id = ?
				AND c.format = ?
				AND u.url <> ?`,
			u.RepoID, u.Format, u.URL); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `
			INSERT INTO repo_upstreams (repo_id, format, url, metadata_ttl, private, proxy, username, password,
				upstream_key, resign, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (repo_id, format) DO UPDATE SET url = excluded.url, metadata_ttl = excluded.metadata_ttl,
				private = excluded.private, proxy = excluded.proxy, username = excluded.username,
				password = excluded.password, upstream_key = excluded.upstream_key, resign = excluded.resign`,
			u.RepoID, u.Format, u.URL, int(u.MetadataTTL/time.Second), database.MustJSON(nonNil(u.Private)), u.Proxy,
			u.Username, u.Password, u.Key, u.Resign, u.CreatedAt)

		return err
	})
}

// DeleteUpstream removes a format's upstream and its cache.
func (s *Store) DeleteUpstream(ctx context.Context, repoID, format string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if err := lockUpstream(ctx, tx, repoID, format); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `DELETE FROM upstream_cache WHERE repo_id = ? AND format = ?`, repoID, format); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `DELETE FROM repo_upstreams WHERE repo_id = ? AND format = ?`, repoID, format)

		return err
	})
}

// lockUpstream locks a format's upstream row for a change of it, PutEntry taking it shared.
func lockUpstream(ctx context.Context, tx *database.Tx, repoID, format string) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM repo_upstreams WHERE repo_id = ? AND format = ? FOR UPDATE`, repoID, format)

	return err
}

const entrySelect = `SELECT repo_id, format, path, status, blob_hash, size, headers, immutable, fetched_at,
	expires_at, last_access_at, pinned FROM upstream_cache`

func scanEntry(row database.Scanner) (*mirrormodel.Entry, error) {
	e := &mirrormodel.Entry{}
	err := row.Scan(&e.RepoID, &e.Format, &e.Path, &e.Status, &e.BlobHash, &e.Size, database.JSON(&e.Headers),
		&e.Immutable, &e.FetchedAt, &e.ExpiresAt, &e.LastAccessAt, &e.Pinned)

	return e, err
}

// Entry reads what was fetched for a path.
func (s *Store) Entry(ctx context.Context, repoID, format, path string) (*mirrormodel.Entry, error) {
	return database.One(s.QueryRow(ctx, entrySelect+` WHERE repo_id = ? AND format = ? AND path = ?`,
		repoID, format, path), scanEntry)
}

// Entries reads the files fetched under a prefix.
func (s *Store) Entries(ctx context.Context, repoID, format, prefix string) ([]*mirrormodel.Entry, error) {
	return database.List(ctx, s.Reader(true), scanEntry, entrySelect+`
		WHERE repo_id = ? AND format = ? AND status = 200 AND starts_with(path, ?)
		ORDER BY path`, repoID, format, prefix)
}

// Pin marks paths as fetched ahead.
func (s *Store) Pin(ctx context.Context, repoID, format string, paths []string) error {
	_, err := s.Exec(ctx, `UPDATE upstream_cache SET pinned = true WHERE repo_id = ? AND format = ? AND path = ANY(?)`,
		repoID, format, paths)

	return err
}

// Unpin releases the paths under prefixes to eviction.
func (s *Store) Unpin(ctx context.Context, repoID, format string, prefixes []string) error {
	_, err := s.Exec(ctx, `
		UPDATE upstream_cache SET pinned = false
		WHERE repo_id = ? AND format = ? AND pinned
			AND EXISTS (SELECT 1 FROM unnest(?::text[]) p WHERE starts_with(path, p))`,
		repoID, format, prefixes)

	return err
}

// IndexEntries reads the files fetched whose path ends in one of suffixes.
func (s *Store) IndexEntries(ctx context.Context, repoID, format string, suffixes []string) ([]*mirrormodel.Entry,
	error,
) {
	return database.List(ctx, s.Reader(true), scanEntry, entrySelect+`
		WHERE repo_id = ? AND format = ? AND status = 200
			AND EXISTS (SELECT 1 FROM unnest(?::text[]) x WHERE right(path, length(x)) = x)
		ORDER BY path`, repoID, format, nonNil(suffixes))
}

// CachedPaths answers which of paths are kept.
func (s *Store) CachedPaths(ctx context.Context, repoID, format string, paths []string) (map[string]bool, error) {
	kept, err := database.List(ctx, s.Reader(true), func(row database.Scanner) (string, error) {
		var p string
		err := row.Scan(&p)

		return p, err
	}, `SELECT path FROM upstream_cache WHERE repo_id = ? AND format = ? AND status = 200 AND path = ANY(?)`,
		repoID, format, nonNil(paths))
	if err != nil {
		return nil, err
	}

	out := make(map[string]bool, len(kept))
	for _, p := range kept {
		out[p] = true
	}

	return out, nil
}

// CacheKeys reads the path and whether it is immutable of every cached file of a format, of a kind when not empty:
// packages, or indexes, those named by their digest among them. The caller sorts and pages them, a package's order
// is its name and version, read from the path by the format.
func (s *Store) CacheKeys(ctx context.Context, repoID, format, q, kind string) ([]*mirrormodel.Entry, error) {
	var w database.Where
	w.And("repo_id = ?", repoID)
	w.And("format = ?", format)
	w.And("status = 200")
	if q != "" {
		w.And("path ILIKE ?", database.Contains(q))
	}

	switch kind {
	case KindPackages:
		w.And("immutable AND NOT " + cachedIndexPath)
	case KindIndexes:
		w.And("(NOT immutable OR " + cachedIndexPath + ")")
	}

	return database.List(ctx, s.Reader(true), func(row database.Scanner) (*mirrormodel.Entry, error) {
		e := &mirrormodel.Entry{}

		return e, row.Scan(&e.Path, &e.Immutable)
	}, `SELECT path, immutable FROM upstream_cache`+w.String(), w.Args()...)
}

// CacheEntries reads the cached files of a format at paths, in no order.
func (s *Store) CacheEntries(ctx context.Context, repoID, format string, paths []string) ([]*mirrormodel.Entry,
	error,
) {
	return database.List(ctx, s.Reader(true), scanEntry, entrySelect+`
		WHERE repo_id = ? AND format = ? AND status = 200 AND path = ANY(?)`, repoID, format, nonNil(paths))
}

// DropEntries drops what was fetched for paths and under prefixes.
func (s *Store) DropEntries(ctx context.Context, repoID, format string, paths, prefixes []string) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM upstream_cache
		WHERE repo_id = ?
			AND format = ?
			AND (path = ANY(?) OR EXISTS (SELECT 1 FROM unnest(?::text[]) p WHERE starts_with(path, p)))`,
		repoID, format, nonNil(paths), nonNil(prefixes)))

	return int(n), err
}

// PutEntry stores what was fetched for a path from the upstream at url, nothing when the repository's upstream is
// another by then: a fetch that outlived a change of upstream leaves nothing behind. An empty url stores it whatever
// the upstream, for an entry already kept.
func (s *Store) PutEntry(ctx context.Context, e *mirrormodel.Entry, url string) error {
	headers := e.Headers
	if headers == nil {
		headers = map[string]string{}
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		if url != "" {
			current, err := database.Value[bool](tx.QueryRow(ctx, `
				SELECT true FROM repo_upstreams WHERE repo_id = ? AND format = ? AND url = ? FOR SHARE`,
				e.RepoID, e.Format, url))
			if err != nil || !current {
				return err
			}
		}

		return putEntry(ctx, tx, e, headers)
	})
}

func putEntry(ctx context.Context, tx *database.Tx, e *mirrormodel.Entry, headers map[string]string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO upstream_cache (repo_id, format, path, status, blob_hash, size, headers, immutable, fetched_at,
			expires_at, last_access_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (repo_id, format, path) DO UPDATE SET
			status = excluded.status,
			blob_hash = excluded.blob_hash,
			size = excluded.size,
			headers = excluded.headers,
			immutable = excluded.immutable,
			fetched_at = excluded.fetched_at,
			expires_at = excluded.expires_at,
			last_access_at = excluded.last_access_at`,
		e.RepoID, e.Format, e.Path, e.Status, e.BlobHash, e.Size, database.MustJSON(headers), e.Immutable, e.FetchedAt,
		e.ExpiresAt, e.LastAccessAt)

	return err
}

// Touch records a read, at most once an hour per path.
func (s *Store) Touch(ctx context.Context, repoID, format, path string, at time.Time) error {
	_, err := s.Exec(ctx, `
		UPDATE upstream_cache
		SET last_access_at = ?
		WHERE repo_id = ?
			AND format = ?
			AND path = ?
			AND last_access_at < ?`,
		at, repoID, format, path, at.Add(-touchEvery))

	return err
}

// Stats is how much each format of a repository has cached.
func (s *Store) Stats(ctx context.Context, repoID string) ([]mirrormodel.Stats, error) {
	return database.List(ctx, s.Reader(true), func(row database.Scanner) (mirrormodel.Stats, error) {
		var st mirrormodel.Stats
		err := row.Scan(&st.Format, &st.Entries, &st.Bytes)

		return st, err
	}, `
		SELECT format, COUNT(*), COALESCE(SUM(size), 0)
		FROM upstream_cache
		WHERE repo_id = ?
			AND status = 200
		GROUP BY format
		ORDER BY format`,
		repoID)
}

// Evict drops unused entries, then the least recently used beyond the cap.
func (s *Store) Evict(ctx context.Context, unusedBefore time.Time, maxBytes int64) (int, error) {
	var total int64
	if !unusedBefore.IsZero() {
		n, err := database.Affected(s.Exec(ctx, `DELETE FROM upstream_cache WHERE last_access_at < ? AND NOT pinned`,
			unusedBefore))
		if err != nil {
			return int(n), err
		}

		total += n
	}

	if maxBytes > 0 {
		// Newest first, a row goes when the rows at least as recent as it hold more than the cap.
		n, err := database.Affected(s.Exec(ctx, `
			DELETE FROM upstream_cache c
			USING (
				SELECT repo_id, format, path,
					SUM(size) OVER (ORDER BY last_access_at DESC, path ROWS UNBOUNDED PRECEDING) AS running
				FROM upstream_cache
				WHERE NOT pinned
			) r
			WHERE r.repo_id = c.repo_id
				AND r.format = c.format
				AND r.path = c.path
				AND r.running > ?`,
			maxBytes))
		total += n
		if err != nil {
			return int(total), err
		}
	}

	return int(total), nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}

	return list
}

const refreshColumns = `repo_id, targets, every_seconds, next_run_at, last_run_at, last_error, last_fetched`

func scanRefresh(row database.Scanner) (*mirrormodel.Refresh, error) {
	r := &mirrormodel.Refresh{}
	err := row.Scan(&r.RepoID, database.JSON(&r.Targets), &r.EverySecs, &r.NextRunAt, database.Time(&r.LastRunAt),
		&r.LastError, &r.LastFetched)

	return r, err
}

// Refresh reads what a mirror keeps fresh.
func (s *Store) Refresh(ctx context.Context, repoID string) (*mirrormodel.Refresh, error) {
	return database.One(s.QueryRow(ctx, `SELECT `+refreshColumns+` FROM mirror_refreshes WHERE repo_id = ?`, repoID),
		scanRefresh)
}

// SetRefresh stores what a mirror keeps fresh, due now.
func (s *Store) SetRefresh(ctx context.Context, r *mirrormodel.Refresh) error {
	now := time.Now().UTC()
	_, err := s.Exec(ctx, `
		INSERT INTO mirror_refreshes (repo_id, targets, every_seconds, next_run_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (repo_id) DO UPDATE SET targets = excluded.targets, every_seconds = excluded.every_seconds,
			next_run_at = excluded.next_run_at, updated_at = excluded.updated_at`,
		r.RepoID, database.MustJSON(nonNil(r.Targets)), r.EverySecs, now, now)

	return err
}

// DeleteRefresh stops keeping a mirror fresh.
func (s *Store) DeleteRefresh(ctx context.Context, repoID string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM mirror_refreshes WHERE repo_id = ?`, repoID))

	return n > 0, err
}

// RunRefreshNow makes a refresh due now.
func (s *Store) RunRefreshNow(ctx context.Context, repoID string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `UPDATE mirror_refreshes SET next_run_at = ? WHERE repo_id = ?`,
		time.Now().UTC(), repoID))

	return n > 0, err
}

// ClaimRefreshes claims the due refreshes.
func (s *Store) ClaimRefreshes(ctx context.Context, lease time.Duration, limit int) ([]*mirrormodel.Refresh, error) {
	now := time.Now().UTC()
	rows, err := s.Query(ctx, `
		UPDATE mirror_refreshes r
		SET claimed_until = ?
		WHERE r.repo_id IN (
			SELECT repo_id FROM mirror_refreshes
			WHERE next_run_at <= ?
				AND (claimed_until IS NULL OR claimed_until < ?)
			ORDER BY next_run_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+refreshColumns,
		now.Add(lease), now, now, limit)
	if err != nil {
		return nil, err
	}

	return database.Collect(rows, scanRefresh)
}

// FinishRefresh records a run and makes the refresh due after its interval.
func (s *Store) FinishRefresh(ctx context.Context, repoID string, at time.Time, runErr string, fetched int) error {
	_, err := s.Exec(ctx, `
		UPDATE mirror_refreshes
		SET claimed_until = NULL,
			last_run_at = ?,
			last_error = ?,
			last_fetched = ?,
			next_run_at = ?::timestamptz + make_interval(secs => every_seconds)
		WHERE repo_id = ?`,
		at, runErr, fetched, at, repoID)

	return err
}
