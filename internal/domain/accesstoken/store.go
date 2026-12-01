package accesstoken

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
)

// Store persists access tokens.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const tokenSelect = `
SELECT
	t.id, t.project_id, COALESCE(t.repo_id::text, ''), COALESCE(r.name, ''), t.name, t.permission,
	COALESCE(u.email, ''), t.created_at, t.expires_at, t.last_used_at
FROM access_tokens t
LEFT JOIN repos r ON r.id = t.repo_id
LEFT JOIN users u ON u.id = t.created_by`

func scanToken(row database.Scanner) (*tokenmodel.Token, error) {
	t := &tokenmodel.Token{}
	if err := row.Scan(&t.ID, &t.ProjectID, &t.RepoID, &t.Repo, &t.Name, &t.Permission, &t.CreatedBy, &t.CreatedAt,
		database.Time(&t.ExpiresAt), database.Time(&t.LastUsedAt)); err != nil {
		return nil, err
	}

	return t, nil
}

// List returns a project's tokens by name, every project's for an empty project.
func (s *Store) List(ctx context.Context, projectID string) ([]*tokenmodel.Token, error) {
	return database.List(ctx, s.Reader(true), scanToken, tokenSelect+`
		WHERE `+database.ProjectClause("t.project_id", false)+`
		ORDER BY t.name`,
		database.ProjectArgs(projectID)...)
}

// Create stores a token with the hash of its secret.
func (s *Store) Create(ctx context.Context, t *tokenmodel.Token, hash, userID string) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO access_tokens (id, project_id, repo_id, name, permission, token_hash, created_by, created_at,
			expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ProjectID, database.NullStr(t.RepoID), t.Name, t.Permission, hash, database.NullStr(userID),
		t.CreatedAt, t.ExpiresAt)

	return err
}

// Delete removes a token of the project by id or name.
func (s *Store) Delete(ctx context.Context, projectID, ref string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM access_tokens
		WHERE project_id = ?
			AND (id::text = ? OR name = ?)`,
		projectID, ref, ref))

	return n > 0, err
}

// Authenticate reads the unexpired token of a hash with its project, (nil, nil) for none.
func (s *Store) Authenticate(ctx context.Context, hash string, now time.Time) (*tokenmodel.Credential, error) {
	return database.One(s.QueryRow(ctx, `
		SELECT t.id, t.name, t.permission, t.project_id, p.name, COALESCE(t.repo_id::text, ''), t.last_used_at,
			COALESCE(t.created_by::text, '')
		FROM access_tokens t
		JOIN projects p ON p.id = t.project_id
		WHERE t.token_hash = ?
			AND (t.expires_at IS NULL OR t.expires_at > ?)`,
		hash, now), func(row database.Scanner) (*tokenmodel.Credential, error) {
		c := &tokenmodel.Credential{}
		err := row.Scan(&c.TokenID, &c.Name, &c.Permission, &c.ProjectID, &c.ProjectName, &c.RepoID,
			database.Time(&c.LastUsedAt), &c.CreatedBy)

		return c, err
	})
}

// Touch records a use.
func (s *Store) Touch(ctx context.Context, id string, at time.Time) error {
	_, err := s.Exec(ctx, `UPDATE access_tokens SET last_used_at = ? WHERE id = ?`, at, id)

	return err
}
