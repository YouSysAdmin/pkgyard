package serviceaccount

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Store persists service accounts and their tokens.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// touchEvery is how stale last_used_at may get before a use writes it again.
const touchEvery = time.Minute

const accountSelect = `
SELECT
	sa.user_id, sa.project_id, sa.name, sa.description,
	COALESCE(m.role_id::text, ''), COALESCE(r.name, ''),
	COALESCE(c.email, ''), sa.created_at
FROM service_accounts sa
LEFT JOIN project_members m ON m.project_id = sa.project_id AND m.user_id = sa.user_id
LEFT JOIN project_roles r ON r.id = m.role_id
LEFT JOIN users c ON c.id = sa.created_by`

func scanAccount(row database.Scanner) (*samodel.ServiceAccount, error) {
	sa := &samodel.ServiceAccount{Tokens: []*samodel.Token{}}
	if err := row.Scan(&sa.ID, &sa.ProjectID, &sa.Name, &sa.Description, &sa.RoleID, &sa.Role,
		&sa.CreatedBy, &sa.CreatedAt); err != nil {
		return nil, err
	}

	return sa, nil
}

const tokenSelect = `
SELECT t.id, t.account_id, t.name, COALESCE(c.email, ''), t.created_at, t.expires_at, t.last_used_at
FROM service_account_tokens t
JOIN service_accounts sa ON sa.user_id = t.account_id
LEFT JOIN users c ON c.id = t.created_by`

func scanToken(row database.Scanner) (*samodel.Token, error) {
	t := &samodel.Token{}
	if err := row.Scan(&t.ID, &t.AccountID, &t.Name, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt,
		database.Time(&t.LastUsedAt)); err != nil {
		return nil, err
	}

	return t, nil
}

// List returns a project's service accounts by name, each with its tokens.
func (s *Store) List(ctx context.Context, projectID string) ([]*samodel.ServiceAccount, error) {
	list, err := database.List(ctx, s, scanAccount, accountSelect+`
		WHERE sa.project_id = ?
		ORDER BY sa.name`,
		projectID)
	if err != nil {
		return nil, err
	}

	tokens, err := database.List(ctx, s, scanToken, tokenSelect+`
		WHERE sa.project_id = ?
		ORDER BY t.created_at, t.id`,
		projectID)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]*samodel.ServiceAccount, len(list))
	for _, sa := range list {
		byID[sa.ID] = sa
	}

	for _, t := range tokens {
		if sa := byID[t.AccountID]; sa != nil {
			sa.Tokens = append(sa.Tokens, t)
		}
	}

	return list, nil
}

// Find fetches one of a project's service accounts by id or name, with its tokens, (nil, nil) when missing.
func (s *Store) Find(ctx context.Context, projectID, ref string) (*samodel.ServiceAccount, error) {
	sa, err := database.One(s.QueryRow(ctx, accountSelect+`
		WHERE sa.project_id = ?
			AND (sa.user_id::text = ? OR sa.name = ?)`,
		projectID, ref, ref), scanAccount)
	if err != nil || sa == nil {
		return nil, err
	}

	sa.Tokens, err = database.List(ctx, s, scanToken, tokenSelect+`
		WHERE t.account_id = ?
		ORDER BY t.created_at, t.id`,
		sa.ID)
	if err != nil {
		return nil, err
	}

	return sa, nil
}

// Create writes the account's users row, its service_accounts row and its membership of the project with its
// role, all or none. sa.CreatedBy is the creator's user id here.
func (s *Store) Create(ctx context.Context, sa *samodel.ServiceAccount, u *usermodel.User) error {
	if sa.CreatedAt.IsZero() {
		sa.CreatedAt = time.Now().UTC()
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (id, email, role, account_type, created_at)
			VALUES (?, ?, ?, ?, ?)`,
			u.ID, u.Email, usermodel.RoleMember, usermodel.AccountService, sa.CreatedAt); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO service_accounts (user_id, project_id, name, description, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			u.ID, sa.ProjectID, sa.Name, sa.Description, database.NullStr(sa.CreatedBy), sa.CreatedAt); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `
			INSERT INTO project_members (project_id, user_id, role_id, owner, created_at)
			VALUES (?, ?, ?, FALSE, ?)`,
			sa.ProjectID, u.ID, sa.RoleID, sa.CreatedAt)

		return err
	})
}

// Update writes the description and the role.
func (s *Store) Update(ctx context.Context, sa *samodel.ServiceAccount) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE service_accounts SET
				description = ?
			WHERE user_id = ?`,
			sa.Description, sa.ID); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `
			UPDATE project_members SET
				role_id = ?
			WHERE project_id = ?
				AND user_id = ?`,
			sa.RoleID, sa.ProjectID, sa.ID)

		return err
	})
}

// Delete removes the account's users row, which takes its membership and its tokens along.
func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `
		DELETE FROM users
		WHERE id = ?
			AND account_type = 'service'`,
		id)

	return err
}

// PutToken stores a new token. t.CreatedBy is the creator's user id here.
func (s *Store) PutToken(ctx context.Context, t *samodel.Token) error {
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO service_account_tokens (id, account_id, name, token_hash, created_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.AccountID, t.Name, t.TokenHash, database.NullStr(t.CreatedBy), t.CreatedAt, t.ExpiresAt)

	return err
}

// DeleteToken revokes one of an account's tokens, reporting whether there was one.
func (s *Store) DeleteToken(ctx context.Context, accountID, id string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM service_account_tokens
		WHERE account_id = ?
			AND id = ?`,
		accountID, id))

	return n == 1, err
}

// Authenticate finds the token of hash unexpired at now, with its account and project, (nil, nil) for none.
func (s *Store) Authenticate(ctx context.Context, hash string, now time.Time) (*samodel.Credential, error) {
	return database.One(s.QueryRow(ctx, `
		SELECT t.id, t.expires_at, t.last_used_at, sa.user_id, sa.name, p.id, p.name
		FROM service_account_tokens t
		JOIN service_accounts sa ON sa.user_id = t.account_id
		JOIN projects p ON p.id = sa.project_id
		WHERE t.token_hash = ?
			AND t.expires_at > ?`,
		hash, now), func(row database.Scanner) (*samodel.Credential, error) {
		var c samodel.Credential
		if err := row.Scan(&c.TokenID, &c.ExpiresAt, database.Time(&c.LastUsedAt), &c.AccountID, &c.AccountName,
			&c.ProjectID, &c.ProjectName); err != nil {
			return nil, err
		}

		return &c, nil
	})
}

// TouchToken records a use at, unless one was recorded within touchEvery, so a busy CI job writes once a minute.
func (s *Store) TouchToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.Exec(ctx, `
		UPDATE service_account_tokens SET
			last_used_at = ?
		WHERE id = ?
			AND (last_used_at IS NULL OR last_used_at < ?)`,
		at, id, at.Add(-touchEvery))

	return err
}
