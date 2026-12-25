package repo

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Store persists repositories.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const repoColumns = `
	r.id, r.project_id, p.name, r.name, r.type, r.visibility, r.description, r.keep_versions, r.protected_tags, r.architectures, r.browse,
	COALESCE(r.signing_key_id::text, ''), COALESCE(k.name, ''), COALESCE(k.fingerprint, ''), r.sign_packages, COALESCE(u.email, ''), r.created_at`

// statColumns read everything the repository r holds, what costs more the more it holds.
const statColumns = `
	(SELECT COALESCE(jsonb_agg(f.format ORDER BY f.format), '[]') FROM (
		SELECT format FROM packages WHERE repo_id = r.id
		UNION
		SELECT format FROM repo_upstreams WHERE repo_id = r.id
	) f),
	(SELECT COUNT(*) FROM packages k WHERE k.repo_id = r.id) + (SELECT COUNT(*) FROM oci_tags t WHERE t.repo_id = r.id) +
	(SELECT COUNT(*) FROM upstream_cache c WHERE c.repo_id = r.id AND ` + mirror.CachedPackage + `),
	(SELECT COALESCE(SUM(d.size), 0) FROM (SELECT DISTINCT k.blob_hash, k.size FROM packages k WHERE k.repo_id = r.id) d) +
	(SELECT COALESCE(SUM(b.size), 0) FROM oci_blobs b WHERE b.repo_id = r.id) +
	(SELECT COALESCE(SUM(c.size), 0) FROM upstream_cache c WHERE c.repo_id = r.id AND c.status = 200)`

const fromRepos = `
FROM repos r
JOIN projects p ON p.id = r.project_id
LEFT JOIN signing_keys k ON k.id = r.signing_key_id
LEFT JOIN users u ON u.id = r.created_by`

// repoSelect reads a repository without its statistics: every file served looks its repository up.
const repoSelect = `SELECT ` + repoColumns + fromRepos

func repoFields(r *repomodel.Repo) []any {
	return []any{&r.ID, &r.ProjectID, &r.Project, &r.Name, &r.Type, &r.Visibility, &r.Description,
		&r.KeepVersions, database.JSON(&r.ProtectedTags), database.JSON(&r.Architectures), &r.Browse, &r.SigningKeyID,
		&r.SigningKey, &r.SigningKeyFingerprint, &r.SignPackages, &r.CreatedBy, &r.CreatedAt}
}

func statFields(r *repomodel.Repo) []any {
	return []any{database.JSON(&r.Formats), &r.PackageCount, &r.Size}
}

func scanRepo(row database.Scanner) (*repomodel.Repo, error) {
	r := &repomodel.Repo{}

	return r, row.Scan(repoFields(r)...)
}

func scanWithStats(row database.Scanner) (*repomodel.Repo, error) {
	r := &repomodel.Repo{}
	if err := row.Scan(append(repoFields(r), statFields(r)...)...); err != nil {
		return nil, err
	}

	typeFormat(r)

	return r, nil
}

// typeFormat makes a repository of a type but system one of its one format, whatever it holds yet, an OCI one's tags
// its packages.
func typeFormat(r *repomodel.Repo) {
	if r.Type != repomodel.System {
		r.Formats = []string{string(r.Type)}
	}
}

// Stats reads what a repository holds into it: its formats, how many packages and their size.
func (s *Store) Stats(ctx context.Context, r *repomodel.Repo) error {
	err := s.QueryRow(ctx, `SELECT `+statColumns+` FROM repos r WHERE r.id = ?`, r.ID).Scan(statFields(r)...)
	if err != nil {
		return err
	}

	typeFormat(r)

	return nil
}

// CountByType is how many repositories there are of each type.
func (s *Store) CountByType(ctx context.Context) (map[string]float64, error) {
	rows, err := s.Reader(true).Query(ctx, `SELECT type, COUNT(*) FROM repos GROUP BY type`)
	if err != nil {
		return nil, err
	}

	defer func() { _ = rows.Close() }()

	out := map[string]float64{}
	for rows.Next() {
		var kind string
		var n float64
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}

		out[kind] = n
	}

	return out, rows.Err()
}

// List returns a project's repositories by name with their statistics, every project's for an empty
// project.
func (s *Store) List(ctx context.Context, projectID string) ([]*repomodel.Repo, error) {
	return database.List(ctx, s.Reader(true), scanWithStats, `SELECT `+repoColumns+`, `+statColumns+fromRepos+`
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

// Update writes what ch changes of a repository and leaves the rest as the row has it now: written back whole, a row
// read a moment ago would undo what another request changed since, a repository made private among it.
func (s *Store) Update(ctx context.Context, id string, ch store.RepoChange) error {
	_, err := s.Exec(ctx, `
		UPDATE repos
		SET name = COALESCE(?, name),
			visibility = COALESCE(?, visibility),
			description = COALESCE(?, description),
			keep_versions = COALESCE(?, keep_versions),
			protected_tags = COALESCE(?, protected_tags),
			architectures = COALESCE(?, architectures),
			browse = COALESCE(?, browse),
			signing_key_id = COALESCE(?, signing_key_id),
			sign_packages = COALESCE(?, sign_packages)
		WHERE id = ?`,
		ch.Name, ch.Visibility, ch.Description, ch.KeepVersions, changedList(ch.ProtectedTags),
		changedList(ch.Architectures), ch.Browse, ch.SigningKeyID, ch.SignPackages, id)

	return err
}

// changedList is a list as its column stores it, NULL for one that does not change.
func changedList(list *[]string) any {
	if list == nil {
		return nil
	}

	return database.MustJSON(nonNil(*list))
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
