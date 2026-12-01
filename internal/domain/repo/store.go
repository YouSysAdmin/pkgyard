package repo

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Store persists repositories.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const repoSelect = `
SELECT
	r.id, r.project_id, p.name, r.name, r.type, r.visibility, r.description, r.keep_versions, r.protected_tags, r.architectures, r.browse,
	COALESCE(r.signing_key_id::text, ''), COALESCE(k.name, ''), COALESCE(k.fingerprint, ''), r.sign_packages, COALESCE(u.email, ''), r.created_at,
	(SELECT COALESCE(jsonb_agg(f.format ORDER BY f.format), '[]') FROM (
		SELECT format FROM packages WHERE repo_id = r.id
		UNION
		SELECT format FROM repo_upstreams WHERE repo_id = r.id
	) f),
	(SELECT COUNT(*) FROM packages k WHERE k.repo_id = r.id) + (SELECT COUNT(*) FROM oci_tags t WHERE t.repo_id = r.id) +
	(SELECT COUNT(*) FROM upstream_cache c WHERE c.repo_id = r.id AND ` + mirror.CachedPackage + `),
	(SELECT COALESCE(SUM(d.size), 0) FROM (SELECT DISTINCT k.blob_hash, k.size FROM packages k WHERE k.repo_id = r.id) d) +
	(SELECT COALESCE(SUM(b.size), 0) FROM oci_blobs b WHERE b.repo_id = r.id) +
	(SELECT COALESCE(SUM(c.size), 0) FROM upstream_cache c WHERE c.repo_id = r.id AND c.status = 200)
FROM repos r
JOIN projects p ON p.id = r.project_id
LEFT JOIN signing_keys k ON k.id = r.signing_key_id
LEFT JOIN users u ON u.id = r.created_by`

func scanRepo(row database.Scanner) (*repomodel.Repo, error) {
	r := &repomodel.Repo{}
	if err := row.Scan(&r.ID, &r.ProjectID, &r.Project, &r.Name, &r.Type, &r.Visibility, &r.Description,
		&r.KeepVersions, database.JSON(&r.ProtectedTags), database.JSON(&r.Architectures), &r.Browse, &r.SigningKeyID, &r.SigningKey, &r.SigningKeyFingerprint, &r.SignPackages, &r.CreatedBy, &r.CreatedAt,
		database.JSON(&r.Formats), &r.PackageCount,
		&r.Size); err != nil {
		return nil, err
	}

	// A repository of a type but system is of its one format whatever it holds yet, an OCI one's tags its packages.
	if r.Type != repomodel.System {
		r.Formats = []string{string(r.Type)}
	}

	return r, nil
}

// List returns a project's repositories by name, every project's for an empty project.
func (s *Store) List(ctx context.Context, projectID string) ([]*repomodel.Repo, error) {
	return database.List(ctx, s.Reader(true), scanRepo, repoSelect+`
		WHERE `+database.ProjectClause("r.project_id", false)+`
		ORDER BY p.name, r.name`,
		database.ProjectArgs(projectID)...)
}

// Get reads a repository by id, (nil, nil) when missing.
func (s *Store) Get(ctx context.Context, id string) (*repomodel.Repo, error) {
	return database.One(s.QueryRow(ctx, repoSelect+` WHERE r.id = ?`, id), scanRepo)
}

// Find reads a repository of the project by id or name, (nil, nil) when missing.
func (s *Store) Find(ctx context.Context, projectID, ref string) (*repomodel.Repo, error) {
	return database.One(s.QueryRow(ctx, repoSelect+`
		WHERE r.project_id = ?
			AND (r.id::text = ? OR r.name = ?)
		LIMIT 1`,
		projectID, ref, ref), scanRepo)
}

// ByPath reads the repository a URL names by its project's name and its own, (nil, nil) when missing.
func (s *Store) ByPath(ctx context.Context, project, name string) (*repomodel.Repo, error) {
	return database.One(s.QueryRow(ctx, repoSelect+`
		WHERE p.name = ?
			AND r.name = ?`,
		project, name), scanRepo)
}

// Create stores a new repository made by the account userID, empty for none.
func (s *Store) Create(ctx context.Context, r *repomodel.Repo, userID string) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO repos (id, project_id, name, type, visibility, description, keep_versions, protected_tags,
			architectures, browse, signing_key_id, sign_packages, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ProjectID, r.Name, r.Type, r.Visibility, r.Description, r.KeepVersions, protected(r.ProtectedTags),
		database.MustJSON(nonNil(r.Architectures)), r.Browse, database.NullStr(r.SigningKeyID),
		r.SignPackages, database.NullStr(userID), r.CreatedAt)

	return err
}

// Update writes what may change of a repository: its name, visibility, description, retention, architectures,
// browsing and key.
func (s *Store) Update(ctx context.Context, r *repomodel.Repo) error {
	_, err := s.Exec(ctx, `
		UPDATE repos
		SET name = ?,
			visibility = ?,
			description = ?,
			keep_versions = ?,
			protected_tags = ?,
			architectures = ?,
			browse = ?,
			signing_key_id = ?,
			sign_packages = ?
		WHERE id = ?`,
		r.Name, r.Visibility, r.Description, r.KeepVersions, protected(r.ProtectedTags),
		database.MustJSON(nonNil(r.Architectures)), r.Browse,
		database.NullStr(r.SigningKeyID), r.SignPackages, r.ID)

	return err
}

// protected is the protected tags as stored, latest when none was ever set.
func protected(tags []string) []byte {
	if tags == nil {
		tags = []string{"latest"}
	}

	return database.MustJSON(tags)
}

// Delete removes a repository, its packages go with it.
func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `DELETE FROM repos WHERE id = ?`, id)

	return err
}

// nonNil is list, or an empty one for nil, so the column holds [] and never null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}

	return list
}
