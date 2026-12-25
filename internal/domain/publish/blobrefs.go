package publish

import (
	"context"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
)

// namedBlobs is every hash a row names, with the size the row says, -1 for none. GC keeps a blob it lists, so a table
// that names blobs is added here and to blobRefs together.
const namedBlobs = `
	SELECT blob_hash AS hash, size FROM packages
	UNION ALL
	SELECT blob_hash, size FROM index_files
	UNION ALL
	SELECT blob_hash, size FROM upstream_cache WHERE blob_hash <> ''
	UNION ALL
	SELECT digest, size FROM oci_blobs
	UNION ALL
	SELECT digest, size FROM oci_manifests
	UNION ALL
	SELECT c, -1 FROM oci_uploads u, jsonb_array_elements_text(u.chunks) c`

// blobRefs is every row that names a blob, the ones Referenced asks about, with where it is served.
const blobRefs = `
	SELECT x.hash, x.kind, p.name AS project, r.name AS repo, x.format, x.path, x.size
	FROM (
		SELECT blob_hash AS hash, 'package' AS kind, repo_id, format,
			path || CASE WHEN dist <> '' THEN ' (' || dist || ')' ELSE '' END AS path, size
		FROM packages
		UNION ALL
		SELECT blob_hash, CASE WHEN superseded_at IS NULL THEN 'index' ELSE 'index, superseded' END, repo_id, format,
			path, size
		FROM index_files
		UNION ALL
		SELECT blob_hash, 'cache', repo_id, format, path, size FROM upstream_cache WHERE blob_hash <> ''
		UNION ALL
		SELECT b.digest, 'image blob', b.repo_id, 'oci', COALESCE(n.images, ''), b.size
		FROM oci_blobs b
		LEFT JOIN (
			SELECT m.repo_id, d AS digest, string_agg(DISTINCT m.image, ', ') AS images
			FROM oci_manifests m, jsonb_array_elements_text(m.blobs) d
			GROUP BY m.repo_id, d
		) n ON n.repo_id = b.repo_id AND n.digest = b.digest
		UNION ALL
		SELECT digest, 'image manifest', repo_id, 'oci', image, size FROM oci_manifests
		UNION ALL
		SELECT c, 'image upload', u.repo_id, 'oci', u.id::text, -1
		FROM oci_uploads u, jsonb_array_elements_text(u.chunks) c
	) x
	JOIN repos r ON r.id = x.repo_id
	JOIN projects p ON p.id = r.project_id`

// blobWhere narrows blobRefs by the filter.
func blobWhere(f store.BlobFilter) (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		conds = append(conds, cond)
		args = append(args, arg)
	}

	if f.Hash != "" {
		add(`x.hash LIKE ?`, strings.ToLower(f.Hash)+"%")
	}

	if f.Project != "" {
		add(`p.name = ?`, f.Project)
	}

	if f.Repo != "" {
		add(`r.name = ?`, f.Repo)
	}

	if f.Format != "" {
		add(`x.format = ?`, f.Format)
	}

	if len(conds) == 0 {
		return "", nil
	}

	return " WHERE " + strings.Join(conds, " AND "), args
}

// BlobRefs lists the rows naming blobs, an operator's view of the store.
func (s *Store) BlobRefs(ctx context.Context, f store.BlobFilter, limit int) ([]store.BlobRef, error) {
	where, args := blobWhere(f)
	rows, err := s.Query(ctx, blobRefs+where+` ORDER BY project, repo, x.format, x.kind, x.path, x.hash LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}

	return database.Collect(rows, func(r database.Scanner) (store.BlobRef, error) {
		var b store.BlobRef
		err := r.Scan(&b.Hash, &b.Kind, &b.Project, &b.Repo, &b.Format, &b.Path, &b.Size)

		return b, err
	})
}

// BlobUsage sums the distinct blobs per repository and over all, a blob of unknown size (an upload chunk) counted
// without bytes.
func (s *Store) BlobUsage(ctx context.Context, f store.BlobFilter) ([]store.BlobUsage, store.BlobUsage, error) {
	where, args := blobWhere(f)
	distinct := `SELECT DISTINCT q.project, q.repo, q.hash, GREATEST(q.size, 0) AS size FROM (` + blobRefs + where + `) q`

	rows, err := s.Query(ctx, `
		SELECT project, repo, COUNT(*), COALESCE(SUM(size), 0)
		FROM (`+distinct+`) d
		GROUP BY project, repo
		ORDER BY project, repo`, args...)
	if err != nil {
		return nil, store.BlobUsage{}, err
	}

	per, err := database.Collect(rows, func(r database.Scanner) (store.BlobUsage, error) {
		var u store.BlobUsage
		err := r.Scan(&u.Project, &u.Repo, &u.Blobs, &u.Bytes)

		return u, err
	})
	if err != nil {
		return nil, store.BlobUsage{}, err
	}

	var total store.BlobUsage
	err = s.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size), 0)
		FROM (SELECT hash, MAX(size) AS size FROM (`+distinct+`) d GROUP BY hash) t`, args...).
		Scan(&total.Blobs, &total.Bytes)

	return per, total, err
}

// EachNamed streams the hashes the rows name in byte order, COLLATE "C" being the order S3 and a directory listing
// keep.
func (s *Store) EachNamed(ctx context.Context, fn func(store.NamedBlob) error) error {
	rows, err := s.Query(ctx, `
		SELECT hash, COALESCE(MIN(size) FILTER (WHERE size >= 0), -1), COALESCE(MAX(size) FILTER (WHERE size >= 0), -1)
		FROM (`+namedBlobs+`) x
		GROUP BY hash
		ORDER BY hash COLLATE "C"`)
	if err != nil {
		return err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var b store.NamedBlob
		if err := rows.Scan(&b.Hash, &b.MinSize, &b.MaxSize); err != nil {
			return err
		}

		if err := fn(b); err != nil {
			return err
		}
	}

	return rows.Err()
}
