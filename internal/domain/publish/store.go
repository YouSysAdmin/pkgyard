package publish

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
)

// Store persists the publish requests and the published index files.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// Request asks for a dist again, moving requested_at, which keeps a publisher that took the older request from
// dropping this one.
func (s *Store) Request(ctx context.Context, repoID, format, dist string, at time.Time) error {
	_, err := s.Exec(ctx, `
		INSERT INTO publish_requests (repo_id, format, dist, requested_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (repo_id, format, dist) DO UPDATE SET requested_at = excluded.requested_at, attempts = 0`,
		repoID, format, dist, at)

	return err
}

// RequestAll asks for every dist the repository holds packages in or has an index of.
func (s *Store) RequestAll(ctx context.Context, repoID string, at time.Time) error {
	_, err := s.Exec(ctx, `
		INSERT INTO publish_requests (repo_id, format, dist, requested_at)
		SELECT ?::uuid, d.format, d.dist, ?
		FROM (
			SELECT format, dist FROM packages WHERE repo_id = ?
			UNION
			SELECT format, dist FROM index_files WHERE repo_id = ?
		) d
		ON CONFLICT (repo_id, format, dist) DO UPDATE SET requested_at = excluded.requested_at, attempts = 0`,
		repoID, at, repoID, repoID)

	return err
}

// Claim takes up to limit requests still since cutoff and not held, holding them for lease.
func (s *Store) Claim(ctx context.Context, cutoff time.Time, lease time.Duration, limit int) ([]store.PublishRequest, error) {
	now := time.Now().UTC()
	rows, err := s.Query(ctx, `
		UPDATE publish_requests p
		SET claimed_until = ?
		WHERE (p.repo_id, p.format, p.dist) IN (
			SELECT repo_id, format, dist
			FROM publish_requests
			WHERE requested_at <= ?
				AND (claimed_until IS NULL OR claimed_until < ?)
			ORDER BY requested_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING p.repo_id, p.format, p.dist, p.requested_at, p.attempts, p.last_error`,
		now.Add(lease), cutoff, now, limit)
	if err != nil {
		return nil, err
	}

	return database.Collect(rows, scanRequest)
}

func scanRequest(row database.Scanner) (store.PublishRequest, error) {
	var r store.PublishRequest
	err := row.Scan(&r.RepoID, &r.Format, &r.Dist, &r.RequestedAt, &r.Attempts, &r.LastError)

	return r, err
}

// Done drops the request when it is as it was claimed, otherwise frees it for the next round.
func (s *Store) Done(ctx context.Context, r store.PublishRequest) error {
	res, err := s.Exec(ctx, `
		DELETE FROM publish_requests
		WHERE repo_id = ?
			AND format = ?
			AND dist = ?
			AND requested_at = ?`,
		r.RepoID, r.Format, r.Dist, r.RequestedAt)

	n, err := database.Affected(res, err)
	if err != nil || n > 0 {
		return err
	}

	_, err = s.Exec(ctx, `
		UPDATE publish_requests
		SET claimed_until = NULL
		WHERE repo_id = ?
			AND format = ?
			AND dist = ?`,
		r.RepoID, r.Format, r.Dist)

	return err
}

// Failed records the reason and holds the request until retry.
func (s *Store) Failed(ctx context.Context, r store.PublishRequest, reason string, retry time.Time) error {
	_, err := s.Exec(ctx, `
		UPDATE publish_requests
		SET attempts = attempts + 1,
			last_error = ?,
			claimed_until = ?
		WHERE repo_id = ?
			AND format = ?
			AND dist = ?`,
		reason, retry, r.RepoID, r.Format, r.Dist)

	return err
}

// Pending lists the repository's requests by dist.
func (s *Store) Pending(ctx context.Context, repoID string) ([]store.PublishRequest, error) {
	return database.List(ctx, s, scanRequest, `
		SELECT repo_id, format, dist, requested_at, attempts, last_error
		FROM publish_requests
		WHERE repo_id = ?
		ORDER BY format, dist`,
		repoID)
}

// Replace swaps the index files of the format's dist for files, keeping an old file the new index lacks as superseded.
func (s *Store) Replace(ctx context.Context, repoID, format, dist string, files []store.IndexFile) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if len(files) == 0 {
			_, err := tx.Exec(ctx, `DELETE FROM index_files WHERE repo_id = ? AND format = ? AND dist = ?`,
				repoID, format, dist)

			return err
		}

		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE index_files
			SET superseded_at = ?
			WHERE repo_id = ?
				AND format = ?
				AND dist = ?
				AND superseded_at IS NULL
				AND NOT (path = ANY(?))`,
			files[0].PublishedAt, repoID, format, dist, paths); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `DELETE FROM index_files WHERE repo_id = ? AND format = ? AND path = ANY(?)`,
			repoID, format, paths); err != nil {
			return err
		}

		for _, f := range files {
			if _, err := tx.Exec(ctx, `
				INSERT INTO index_files (repo_id, format, dist, path, blob_hash, size, published_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				repoID, format, dist, f.Path, f.BlobHash, f.Size, f.PublishedAt); err != nil {
				return err
			}
		}

		return nil
	})
}

// DropSuperseded removes the index files superseded before cutoff.
func (s *Store) DropSuperseded(ctx context.Context, cutoff time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM index_files WHERE superseded_at < ?`, cutoff))

	return int(n), err
}

// Backlog counts the requests waiting and the failing ones among them.
func (s *Store) Backlog(ctx context.Context) (int, int, error) {
	var waiting, failing int
	err := s.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE last_error <> '')
		FROM publish_requests`).Scan(&waiting, &failing)

	return waiting, failing, err
}

// Referenced is which of hashes a package or an index file names.
func (s *Store) Referenced(ctx context.Context, hashes []string) (map[string]bool, error) {
	rows, err := s.Query(ctx, `
		SELECT blob_hash FROM packages WHERE blob_hash = ANY(?)
		UNION
		SELECT blob_hash FROM index_files WHERE blob_hash = ANY(?)
		UNION
		SELECT blob_hash FROM upstream_cache WHERE blob_hash = ANY(?)
		UNION
		SELECT digest FROM oci_blobs WHERE digest = ANY(?)
		UNION
		SELECT digest FROM oci_manifests WHERE digest = ANY(?)
		UNION
		SELECT c FROM oci_uploads u, jsonb_array_elements_text(u.chunks) c WHERE c = ANY(?)`,
		hashes, hashes, hashes, hashes, hashes, hashes)
	if err != nil {
		return nil, err
	}

	list, err := database.Collect(rows, database.Scan[string])
	out := make(map[string]bool, len(list))
	for _, h := range list {
		out[h] = true
	}

	return out, err
}

const fileSelect = `SELECT format, dist, path, blob_hash, size, published_at FROM index_files`

func scanFile(row database.Scanner) (*store.IndexFile, error) {
	f := &store.IndexFile{}
	err := row.Scan(&f.Format, &f.Dist, &f.Path, &f.BlobHash, &f.Size, &f.PublishedAt)

	return f, err
}

// File reads one published file of a format, current or superseded, (nil, nil) when there is none at path.
func (s *Store) File(ctx context.Context, repoID, format, path string) (*store.IndexFile, error) {
	return database.One(s.QueryRow(ctx, fileSelect+` WHERE repo_id = ? AND format = ? AND path = ?`,
		repoID, format, path), scanFile)
}

// Files lists the repository's published files by path.
func (s *Store) Files(ctx context.Context, repoID string) ([]store.IndexFile, error) {
	list, err := database.List(ctx, s, scanFile, fileSelect+`
		WHERE repo_id = ?
			AND superseded_at IS NULL
		ORDER BY format, path`,
		repoID)
	out := make([]store.IndexFile, 0, len(list))
	for _, f := range list {
		out = append(out, *f)
	}

	return out, err
}
