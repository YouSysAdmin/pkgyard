package pkg

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Store persists packages.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// listColumns leaves the fields out, a list does not need them and they can be large.
const listColumns = `
	k.id, k.repo_id, k.format, k.dist, k.component, k.name, k.version, k.arch, k.path, k.blob_hash, k.content_hash,
	k.size, k.md5, k.sha1, k.sha512, k.summary, COALESCE(u.email, NULLIF(k.uploaded_by_label, ''), ''), k.created_at`

const fromPackages = `
FROM packages k
LEFT JOIN users u ON u.id = k.uploaded_by`

func scanPackage(row database.Scanner) (*repomodel.Package, error) {
	p := &repomodel.Package{}
	if err := row.Scan(&p.ID, &p.RepoID, &p.Format, &p.Dist, &p.Component, &p.Name, &p.Version, &p.Arch, &p.Path, &p.BlobHash,
		&p.ContentHash, &p.Size, &p.MD5, &p.SHA1, &p.SHA512, &p.Summary, &p.UploadedBy, &p.CreatedAt); err != nil {
		return nil, err
	}

	return p, nil
}

func scanFull(row database.Scanner) (*repomodel.Package, error) {
	p := &repomodel.Package{Fields: map[string]any{}}
	if err := row.Scan(&p.ID, &p.RepoID, &p.Format, &p.Dist, &p.Component, &p.Name, &p.Version, &p.Arch, &p.Path, &p.BlobHash,
		&p.ContentHash, &p.Size, &p.MD5, &p.SHA1, &p.SHA512, &p.Summary, &p.UploadedBy, &p.CreatedAt,
		database.JSON(&p.Fields)); err != nil {
		return nil, err
	}

	return p, nil
}

// List pages a repository's packages by name, then newest first.
func (s *Store) List(ctx context.Context, f store.PackageFilter, limit, offset int) ([]*repomodel.Package, int, error) {
	var w database.Where
	w.And("k.repo_id = ?", f.RepoID)
	for _, c := range []struct{ col, v string }{{"k.format", f.Format}, {"k.dist", f.Dist}, {"k.component", f.Component}, {"k.arch", f.Arch}} {
		if c.v != "" {
			w.And(c.col+" = ?", c.v)
		}
	}

	if f.Name != "" {
		w.And("k.name ILIKE ?", database.Contains(f.Name))
	}

	return database.Page(ctx, s.Reader(true),
		`SELECT COUNT(*) FROM packages k `+w.String(),
		`SELECT `+listColumns+fromPackages+` `+w.String()+`
		ORDER BY k.name, k.created_at DESC, k.id
		LIMIT ? OFFSET ?`,
		w.Args(), limit, offset, scanPackage)
}

// Get reads a package with its fields, (nil, nil) when missing.
func (s *Store) Get(ctx context.Context, id string) (*repomodel.Package, error) {
	return database.One(s.QueryRow(ctx, `SELECT `+listColumns+`, k.fields`+fromPackages+` WHERE k.id = ?`, id),
		scanFull)
}

// AtPath reads a package of the repository's format served at path with its fields, the oldest when several dists
// hold the file.
func (s *Store) AtPath(ctx context.Context, repoID, format, path string) (*repomodel.Package, error) {
	return database.One(s.QueryRow(ctx, `SELECT `+listColumns+`, k.fields`+fromPackages+`
		WHERE k.repo_id = ?
			AND k.format = ?
			AND k.path = ?
		ORDER BY k.created_at
		LIMIT 1`,
		repoID, format, path), scanFull)
}

// InDist reads every package of a format's dist with its fields.
func (s *Store) InDist(ctx context.Context, repoID, format, dist string) ([]*repomodel.Package, error) {
	return database.List(ctx, s, scanFull, `SELECT `+listColumns+`, k.fields`+fromPackages+`
		WHERE k.repo_id = ?
			AND k.format = ?
			AND k.dist = ?
		ORDER BY k.name, k.version, k.arch`,
		repoID, format, dist)
}

// Create stores a new package. userID names the uploader's account, empty for an access token, and p.UploadedBy
// is kept as the label it was uploaded under.
func (s *Store) Create(ctx context.Context, p *repomodel.Package, userID string) error {
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}

	if p.Fields == nil {
		p.Fields = map[string]any{}
	}

	if p.ContentHash == "" {
		p.ContentHash = p.BlobHash
	}

	_, err := s.Exec(ctx, `
		INSERT INTO packages (id, repo_id, format, dist, component, name, version, arch, path, blob_hash,
			content_hash, size, md5, sha1, sha512, summary, fields, uploaded_by, uploaded_by_label, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.RepoID, p.Format, p.Dist, p.Component, p.Name, p.Version, p.Arch, p.Path, p.BlobHash,
		p.ContentHash, p.Size,
		p.MD5, p.SHA1, p.SHA512, p.Summary, database.MustJSON(p.Fields), database.NullStr(userID), p.UploadedBy,
		p.CreatedAt)

	return err
}

// SetContentHash keeps a package's content hash, worked out of its file for a row stored without one.
func (s *Store) SetContentHash(ctx context.Context, id, hash string) error {
	_, err := s.Exec(ctx, `UPDATE packages SET content_hash = ? WHERE id = ?`, hash, id)

	return err
}

// Delete removes a package. Its blob stays for the sweep, another package may name it.
func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `DELETE FROM packages WHERE id = ?`, id)

	return err
}

// Dists lists where the repository holds packages, by format, dist, component and architecture.
func (s *Store) Dists(ctx context.Context, repoID string) ([]store.Dist, error) {
	return database.List(ctx, s.Reader(true), func(row database.Scanner) (store.Dist, error) {
		var d store.Dist
		err := row.Scan(&d.Format, &d.Dist, &d.Component, &d.Arch, &d.Packages)

		return d, err
	}, `
		SELECT format, dist, component, arch, COUNT(*)
		FROM packages
		WHERE repo_id = ?
		GROUP BY format, dist, component, arch
		ORDER BY format, dist, component, arch`,
		repoID)
}

// Files lists the paths the repository serves its packages at, the first upload of a path when several dists hold
// it.
func (s *Store) Files(ctx context.Context, repoID string) ([]store.PackageFile, error) {
	return database.List(ctx, s.Reader(true), func(row database.Scanner) (store.PackageFile, error) {
		var f store.PackageFile
		err := row.Scan(&f.Format, &f.Path, &f.Size, &f.CreatedAt, &f.DetachedSig)

		return f, err
	}, `
		SELECT DISTINCT ON (format, path) format, path, size, created_at,
			fields ->> '`+pkgformat.FieldDetachedSig+`' IS NOT NULL
		FROM packages
		WHERE repo_id = ?
		ORDER BY format, path, created_at`,
		repoID)
}

// FormatStats counts every repository's packages and their bytes by format.
func (s *Store) FormatStats(ctx context.Context) (count, size map[string]float64, err error) {
	count, size = map[string]float64{}, map[string]float64{}
	rows, err := s.Reader(true).Query(ctx, `SELECT format, COUNT(*), COALESCE(SUM(size), 0) FROM packages GROUP BY format`)
	if err != nil {
		return nil, nil, err
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var f string
		var n, b float64
		if err := rows.Scan(&f, &n, &b); err != nil {
			return nil, nil, err
		}

		count[f], size[f] = n, b
	}

	return count, size, rows.Err()
}

// Named reads every version of a package of a format with its fields, oldest first.
func (s *Store) Named(ctx context.Context, repoID, format, name string) ([]*repomodel.Package, error) {
	return database.List(ctx, s, scanFull, `SELECT `+listColumns+`, k.fields`+fromPackages+`
		WHERE k.repo_id = ?
			AND k.format = ?
			AND k.name = ?
		ORDER BY k.created_at, k.id`,
		repoID, format, name)
}

// InFormat reads every package of a format of the repository with its fields, oldest first.
func (s *Store) InFormat(ctx context.Context, repoID, format string) ([]*repomodel.Package, error) {
	return database.List(ctx, s, scanFull, `SELECT `+listColumns+`, k.fields`+fromPackages+`
		WHERE k.repo_id = ?
			AND k.format = ?
		ORDER BY k.created_at, k.id`,
		repoID, format)
}

const snapshotSelect = `
SELECT s.format, s.dist, s.source, s.created_by, s.created_at,
	(SELECT COUNT(*) FROM packages k WHERE k.repo_id = s.repo_id AND k.format = s.format AND k.dist = s.dist)
FROM snapshots s`

func scanSnapshot(row database.Scanner) (store.Snapshot, error) {
	var s store.Snapshot
	err := row.Scan(&s.Format, &s.Dist, &s.Source, &s.CreatedBy, &s.CreatedAt, &s.Packages)

	return s, err
}

// Snapshots lists a repository's snapshots.
func (s *Store) Snapshots(ctx context.Context, repoID string) ([]store.Snapshot, error) {
	return database.List(ctx, s.Reader(true), scanSnapshot, snapshotSelect+`
		WHERE s.repo_id = ?
		ORDER BY s.format, s.dist`,
		repoID)
}

// Snapshot reads the snapshot a dist is.
func (s *Store) Snapshot(ctx context.Context, repoID, format, dist string) (*store.Snapshot, error) {
	return database.One(s.QueryRow(ctx, snapshotSelect+`
		WHERE s.repo_id = ?
			AND s.format = ?
			AND s.dist = ?`,
		repoID, format, dist), func(row database.Scanner) (*store.Snapshot, error) {
		sn, err := scanSnapshot(row)

		return &sn, err
	})
}

// CreateSnapshot marks a dist as a snapshot.
func (s *Store) CreateSnapshot(ctx context.Context, repoID string, sn *store.Snapshot) error {
	if sn.CreatedAt.IsZero() {
		sn.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO snapshots (repo_id, format, dist, source, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		repoID, sn.Format, sn.Dist, sn.Source, sn.CreatedBy, sn.CreatedAt)

	return err
}

// DeleteSnapshot removes a snapshot and its packages.
func (s *Store) DeleteSnapshot(ctx context.Context, repoID, format, dist string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM packages WHERE repo_id = ? AND format = ? AND dist = ?`,
			repoID, format, dist); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `DELETE FROM snapshots WHERE repo_id = ? AND format = ? AND dist = ?`,
			repoID, format, dist)

		return err
	})
}

// Names reads the distinct names of a format's packages in the repository, sorted, limited to among when it is not
// nil.
func (s *Store) Names(ctx context.Context, repoID, format string, among []string) ([]string, error) {
	var w database.Where
	w.And("repo_id = ?", repoID)
	w.And("format = ?", format)
	if among != nil {
		w.And("name = ANY(?)", among)
	}

	return database.List(ctx, s.Reader(true), database.Scan[string],
		`SELECT DISTINCT name FROM packages `+w.String()+` ORDER BY name`, w.Args()...)
}
