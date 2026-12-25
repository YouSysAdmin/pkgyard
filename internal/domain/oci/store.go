package oci

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// Store persists the OCI repositories' blobs, manifests, tags and uploads.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// LinkBlob links a blob to a repository.
func (s *Store) LinkBlob(ctx context.Context, repoID, digest string, size int64) error {
	_, err := s.Exec(ctx, `
		INSERT INTO oci_blobs (repo_id, digest, size, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (repo_id, digest) DO NOTHING`,
		repoID, digest, size, time.Now().UTC())

	return err
}

// BlobSize is a linked blob's size.
func (s *Store) BlobSize(ctx context.Context, repoID, digest string) (int64, bool, error) {
	var size int64
	err := s.QueryRow(ctx, `SELECT size FROM oci_blobs WHERE repo_id = ? AND digest = ?`, repoID, digest).Scan(&size)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}

	return size, err == nil, err
}

// UnlinkBlob removes a blob from a repository.
func (s *Store) UnlinkBlob(ctx context.Context, repoID, digest string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM oci_blobs WHERE repo_id = ? AND digest = ?`, repoID, digest))

	return n > 0, err
}

// Unlinked are the digests the repository has no blob of.
func (s *Store) Unlinked(ctx context.Context, repoID string, digests []string) ([]string, error) {
	return database.List(ctx, s.Reader(false), database.Scan[string], `
		SELECT d FROM unnest(?::text[]) d
		WHERE NOT EXISTS (SELECT 1 FROM oci_blobs b WHERE b.repo_id = ? AND b.digest = d)`,
		digests, repoID)
}

// CreateUpload starts an upload.
func (s *Store) CreateUpload(ctx context.Context, u *ocimodel.Upload) error {
	_, err := s.Exec(ctx, `
		INSERT INTO oci_uploads (id, repo_id, chunks, size, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.RepoID, database.MustJSON(u.Chunks), u.Size, u.CreatedAt, u.UpdatedAt)

	return err
}

// Upload reads an upload of a repository.
func (s *Store) Upload(ctx context.Context, repoID, id string) (*ocimodel.Upload, error) {
	u, err := database.One(s.QueryRow(ctx, `
		SELECT id, repo_id, chunks, size, created_at, updated_at FROM oci_uploads WHERE repo_id = ? AND id = ?`,
		repoID, id), func(row database.Scanner) (*ocimodel.Upload, error) {
		u := &ocimodel.Upload{}
		err := row.Scan(&u.ID, &u.RepoID, database.JSON(&u.Chunks), &u.Size, &u.CreatedAt, &u.UpdatedAt)

		return u, err
	})
	if database.MalformedID(err) {
		return nil, nil
	}

	return u, err
}

// AppendChunk adds a chunk to an upload at offset.
func (s *Store) AppendChunk(ctx context.Context, id, chunk string, size, offset int64) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `
		UPDATE oci_uploads SET chunks = chunks || jsonb_build_array(?::text), size = size + ?, updated_at = ?
		WHERE id = ? AND size = ?`,
		chunk, size, time.Now().UTC(), id, offset))

	return n > 0, err
}

// DeleteUpload drops an upload.
func (s *Store) DeleteUpload(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `DELETE FROM oci_uploads WHERE id = ?`, id)

	return err
}

// PutManifest stores a manifest and points tag at it.
func (s *Store) PutManifest(ctx context.Context, m *ocimodel.Manifest, tag string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO oci_manifests (repo_id, image, digest, media_type, artifact_type, size, subject, blobs, children,
				platforms, pushed_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (repo_id, image, digest) DO NOTHING`,
			m.RepoID, m.Image, m.Digest, m.MediaType, m.ArtifactType, m.Size, m.Subject, database.MustJSON(m.Blobs),
			database.MustJSON(m.Children), database.MustJSON(m.Platforms), m.PushedBy, m.CreatedAt); err != nil {
			return err
		}

		if tag == "" {
			return nil
		}

		_, err := tx.Exec(ctx, `
			INSERT INTO oci_tags (repo_id, image, tag, digest, pushed_by, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (repo_id, image, tag) DO UPDATE
				SET digest = excluded.digest, pushed_by = excluded.pushed_by, updated_at = excluded.updated_at`,
			m.RepoID, m.Image, tag, m.Digest, m.PushedBy, m.CreatedAt)

		return err
	})
}

const manifestColumns = `m.repo_id, m.image, m.digest, m.media_type, m.artifact_type, m.size, m.subject, m.blobs,
	m.children, m.platforms, m.pushed_by, m.created_at`

func scanManifest(row database.Scanner) (*ocimodel.Manifest, error) {
	m := &ocimodel.Manifest{}
	err := row.Scan(&m.RepoID, &m.Image, &m.Digest, &m.MediaType, &m.ArtifactType, &m.Size, &m.Subject,
		database.JSON(&m.Blobs), database.JSON(&m.Children), database.JSON(&m.Platforms), &m.PushedBy, &m.CreatedAt)

	return m, err
}

// Manifest reads a manifest by its digest.
func (s *Store) Manifest(ctx context.Context, repoID, image, digest string) (*ocimodel.Manifest, error) {
	return database.One(s.QueryRow(ctx, `SELECT `+manifestColumns+` FROM oci_manifests m
		WHERE m.repo_id = ? AND m.image = ? AND m.digest = ?`, repoID, image, digest), scanManifest)
}

// Tagged reads the manifest a tag points at.
func (s *Store) Tagged(ctx context.Context, repoID, image, tag string) (*ocimodel.Manifest, error) {
	return database.One(s.QueryRow(ctx, `SELECT `+manifestColumns+` FROM oci_tags t
		JOIN oci_manifests m ON m.repo_id = t.repo_id AND m.image = t.image AND m.digest = t.digest
		WHERE t.repo_id = ? AND t.image = ? AND t.tag = ?`, repoID, image, tag), scanManifest)
}

// Missing are the digests the image has no manifest of.
func (s *Store) Missing(ctx context.Context, repoID, image string, digests []string) ([]string, error) {
	return database.List(ctx, s.Reader(false), database.Scan[string], `
		SELECT d FROM unnest(?::text[]) d
		WHERE NOT EXISTS (SELECT 1 FROM oci_manifests m WHERE m.repo_id = ? AND m.image = ? AND m.digest = d)`,
		digests, repoID, image)
}

// Tags lists an image's tags.
func (s *Store) Tags(ctx context.Context, repoID, image, last string, n int) ([]string, error) {
	limit := "ALL"
	if n > 0 {
		limit = "?"
	}

	args := []any{repoID, image, last}
	if n > 0 {
		args = append(args, n)
	}

	return database.List(ctx, s.Reader(false), database.Scan[string], `
		SELECT tag FROM oci_tags WHERE repo_id = ? AND image = ? AND tag > ? ORDER BY tag LIMIT `+limit, args...)
}

// TagList reads tags with what they point at.
func (s *Store) TagList(ctx context.Context, repoID string, image *string) ([]*ocimodel.Tag, error) {
	query := `SELECT image, tag, digest, pushed_by, updated_at FROM oci_tags WHERE repo_id = ?`
	args := []any{repoID}
	if image != nil {
		query += ` AND image = ?`
		args = append(args, *image)
	}

	// Read on the primary: retention deletes by what it reads.
	return database.List(ctx, s.Reader(false), func(row database.Scanner) (*ocimodel.Tag, error) {
		t := &ocimodel.Tag{}
		err := row.Scan(&t.Image, &t.Tag, &t.Digest, &t.PushedBy, &t.UpdatedAt)

		return t, err
	}, query+` ORDER BY image, updated_at DESC, tag`, args...)
}

// Manifests reads every manifest of a repository, on the primary: retention deletes by what it reads.
func (s *Store) Manifests(ctx context.Context, repoID string) ([]*ocimodel.Manifest, error) {
	return database.List(ctx, s.Reader(false), scanManifest, `SELECT `+manifestColumns+` FROM oci_manifests m
		WHERE m.repo_id = ? ORDER BY m.image, m.created_at`, repoID)
}

// BlobSizes are the sizes of a repository's blobs.
func (s *Store) BlobSizes(ctx context.Context, repoID string) (map[string]int64, error) {
	rows, err := s.Reader(true).Query(ctx, `SELECT digest, size FROM oci_blobs WHERE repo_id = ?`, repoID)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	out := map[string]int64{}
	for rows.Next() {
		var d string
		var n int64
		if err := rows.Scan(&d, &n); err != nil {
			return nil, err
		}

		out[d] = n
	}

	return out, rows.Err()
}

// Referrers reads the manifests whose subject is digest.
func (s *Store) Referrers(ctx context.Context, repoID, image, digest string) ([]*ocimodel.Manifest, error) {
	return database.List(ctx, s.Reader(false), scanManifest, `SELECT `+manifestColumns+` FROM oci_manifests m
		WHERE m.repo_id = ? AND m.image = ? AND m.subject = ? ORDER BY m.created_at`, repoID, image, digest)
}

// DeleteManifest removes a manifest and its tags.
func (s *Store) DeleteManifest(ctx context.Context, repoID, image, digest string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM oci_manifests WHERE repo_id = ? AND image = ? AND digest = ?`,
		repoID, image, digest))

	return n > 0, err
}

// DeleteImage removes every manifest of an image and its tags.
func (s *Store) DeleteImage(ctx context.Context, repoID, image string) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM oci_manifests WHERE repo_id = ? AND image = ?`, repoID, image))

	return int(n), err
}

// DeleteTag removes a tag.
func (s *Store) DeleteTag(ctx context.Context, repoID, image, tag string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM oci_tags WHERE repo_id = ? AND image = ? AND tag = ?`,
		repoID, image, tag))

	return n > 0, err
}

// PruneTag removes a tag while it still points where t says, pushed when t says: a tag pushed again since it was
// read stays.
func (s *Store) PruneTag(ctx context.Context, repoID string, t *ocimodel.Tag) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM oci_tags WHERE repo_id = ? AND image = ? AND tag = ? AND digest = ? AND updated_at = ?`,
		repoID, t.Image, t.Tag, t.Digest, t.UpdatedAt))

	return n > 0, err
}

// PruneManifest removes a manifest made before then while no tag points at it and no index names it, as it was
// when it was read: a tag or an index pushed since keeps it.
func (s *Store) PruneManifest(ctx context.Context, repoID, image, digest string, before time.Time) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM oci_manifests m
		WHERE m.repo_id = ? AND m.image = ? AND m.digest = ? AND m.created_at < ?
			AND NOT EXISTS (SELECT 1 FROM oci_tags t
				WHERE t.repo_id = m.repo_id AND t.image = m.image AND t.digest = m.digest)
			AND NOT EXISTS (SELECT 1 FROM oci_manifests p
				WHERE p.repo_id = m.repo_id AND p.image = m.image AND p.children @> jsonb_build_array(m.digest))`,
		repoID, image, digest, before))

	return n > 0, err
}

// Retained are the OCI repositories without an upstream whose retention is on.
func (s *Store) Retained(ctx context.Context) ([]store.Retention, error) {
	return database.List(ctx, s.Reader(false), func(row database.Scanner) (store.Retention, error) {
		var r store.Retention
		err := row.Scan(&r.RepoID, &r.Keep, database.JSON(&r.Protected))

		return r, err
	}, `
		SELECT r.id, r.keep_versions, r.protected_tags
		FROM repos r
		WHERE r.type = 'oci'
			AND r.keep_versions > 0
			AND NOT EXISTS (SELECT 1 FROM repo_upstreams u WHERE u.repo_id = r.id)`)
}

// DropUploads drops the uploads untouched since before.
func (s *Store) DropUploads(ctx context.Context, before time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM oci_uploads WHERE updated_at < ?`, before))

	return int(n), err
}

// UnlinkUnused unlinks the blobs no manifest of their repository names. The manifests' blobs are listed once and
// joined: asking of each blob whether some manifest contains it reads every manifest for every blob.
func (s *Store) UnlinkUnused(ctx context.Context, before time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM oci_blobs b
		WHERE b.created_at < ?
			AND NOT EXISTS (SELECT 1 FROM oci_manifests m, jsonb_array_elements_text(m.blobs) d
				WHERE m.repo_id = b.repo_id AND d = b.digest)`,
		before))

	return int(n), err
}

const syncColumns = `id, repo_id, image, tags, keep, platforms, every_seconds, next_run_at, last_run_at, last_error,
	last_fetched, created_by, created_at`

func scanSyncRule(row database.Scanner) (*ocimodel.SyncRule, error) {
	r := &ocimodel.SyncRule{}
	err := row.Scan(&r.ID, &r.RepoID, &r.Image, &r.Tags, &r.Keep, database.JSON(&r.Platforms), &r.EverySecs,
		&r.NextRunAt, database.Time(&r.LastRunAt), &r.LastError, database.JSON(&r.LastFetched), &r.CreatedBy,
		&r.CreatedAt)

	return r, err
}

// SyncRules lists sync rules.
func (s *Store) SyncRules(ctx context.Context, repoID string) ([]*ocimodel.SyncRule, error) {
	return database.List(ctx, s.Reader(false), scanSyncRule, `SELECT `+syncColumns+` FROM oci_sync_rules
		WHERE ? = '' OR repo_id::text = ? ORDER BY image, tags`, repoID, repoID)
}

// CreateSyncRule adds a sync rule.
func (s *Store) CreateSyncRule(ctx context.Context, r *ocimodel.SyncRule) error {
	_, err := s.Exec(ctx, `
		INSERT INTO oci_sync_rules (id, repo_id, image, tags, keep, platforms, every_seconds, next_run_at, created_by,
			created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.RepoID, r.Image, r.Tags, r.Keep, database.MustJSON(r.Platforms), r.EverySecs, r.NextRunAt, r.CreatedBy,
		r.CreatedAt)

	return err
}

// UpdateSyncRule writes what may change of a rule.
func (s *Store) UpdateSyncRule(ctx context.Context, r *ocimodel.SyncRule) error {
	_, err := s.Exec(ctx, `
		UPDATE oci_sync_rules
		SET image = ?, tags = ?, keep = ?, platforms = ?, every_seconds = ?, next_run_at = ?
		WHERE id = ?`,
		r.Image, r.Tags, r.Keep, database.MustJSON(r.Platforms), r.EverySecs, r.NextRunAt, r.ID)

	return err
}

// DeleteSyncRule removes a sync rule.
func (s *Store) DeleteSyncRule(ctx context.Context, repoID, id string) (*ocimodel.SyncRule, error) {
	r, err := database.One(s.QueryRow(ctx, `DELETE FROM oci_sync_rules WHERE repo_id = ? AND id = ?
		RETURNING `+syncColumns, repoID, id), scanSyncRule)
	if database.MalformedID(err) {
		return nil, nil
	}

	return r, err
}

// RunSyncRuleNow makes a rule due now.
func (s *Store) RunSyncRuleNow(ctx context.Context, repoID, id string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `UPDATE oci_sync_rules SET next_run_at = ? WHERE repo_id = ? AND id = ?`,
		time.Now().UTC(), repoID, id))
	if database.MalformedID(err) {
		return false, nil
	}

	return n > 0, err
}

// ClaimSyncRules claims the due rules.
func (s *Store) ClaimSyncRules(ctx context.Context, lease time.Duration, limit int) ([]*ocimodel.SyncRule, error) {
	now := time.Now().UTC()
	rows, err := s.Query(ctx, `
		UPDATE oci_sync_rules r
		SET claimed_until = ?
		WHERE r.id IN (
			SELECT id FROM oci_sync_rules
			WHERE next_run_at <= ?
				AND (claimed_until IS NULL OR claimed_until < ?)
			ORDER BY next_run_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+syncColumns,
		now.Add(lease), now, now, limit)
	if err != nil {
		return nil, err
	}

	return database.Collect(rows, scanSyncRule)
}

// FinishSyncRule records a run and makes the rule due after its interval.
func (s *Store) FinishSyncRule(ctx context.Context, id string, at time.Time, runErr string, fetched []string) error {
	if fetched == nil {
		fetched = []string{}
	}

	_, err := s.Exec(ctx, `
		UPDATE oci_sync_rules
		SET claimed_until = NULL,
			last_run_at = ?,
			last_error = ?,
			last_fetched = ?,
			next_run_at = ?::timestamptz + make_interval(secs => every_seconds)
		WHERE id = ?`,
		at, runErr, database.MustJSON(fetched), at, id)

	return err
}
