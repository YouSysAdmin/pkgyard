package passkey

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/user"
	passkeymodel "github.com/yousysadmin/pkgyard/internal/models/passkey"
)

// Store persists passkeys.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

// ListForUser returns the account's passkeys, oldest first.
func (s *Store) ListForUser(ctx context.Context, userID string) ([]*passkeymodel.Passkey, error) {
	return database.List(ctx, s, func(row database.Scanner) (*passkeymodel.Passkey, error) {
		p := &passkeymodel.Passkey{}
		err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.Name, &p.Credential, &p.CreatedAt,
			database.Time(&p.LastUsedAt))

		return p, err
	}, `
		SELECT id, user_id, credential_id, name, credential, created_at, last_used_at
		FROM passkeys
		WHERE user_id = ?
		ORDER BY created_at`, userID)
}

// Put stores a new passkey.
func (s *Store) Put(ctx context.Context, p *passkeymodel.Passkey) error {
	_, err := s.Exec(ctx, `
		INSERT INTO passkeys (id, user_id, credential_id, name, credential, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, p.ID, p.UserID, p.CredentialID, p.Name, p.Credential, p.CreatedAt)

	return err
}

// Add stores a passkey while the account holds fewer than limit, with the recovery codes of a first factor in the
// same transaction, nil keeping those it holds. The account's row is locked, so enrolments finished together count
// each other. False is an account at its limit, nothing stored.
func (s *Store) Add(ctx context.Context, p *passkeymodel.Passkey, limit int, recovery []string) (bool, error) {
	added := false
	err := s.InTx(ctx, func(tx *database.Tx) error {
		var held int
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT COUNT(*) FROM passkeys WHERE user_id = u.id) FROM users u WHERE u.id = ? FOR UPDATE`,
			p.UserID).Scan(&held); err != nil {
			return err
		}

		if held >= limit {
			return nil
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO passkeys (id, user_id, credential_id, name, credential, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, p.ID, p.UserID, p.CredentialID, p.Name, p.Credential, p.CreatedAt); err != nil {
			return err
		}

		added = true
		if recovery == nil {
			return nil
		}

		return user.ReplaceRecoveryCodesTx(ctx, tx, p.UserID, recovery)
	})

	return added, err
}

// RecordUse keeps the credential's new sign counter and the time.
func (s *Store) RecordUse(ctx context.Context, id, credential string, at time.Time) error {
	_, err := s.Exec(ctx, `UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ?`, credential, at, id)

	return err
}

// Rename relabels one of the account's passkeys.
func (s *Store) Rename(ctx context.Context, userID, id, name string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `UPDATE passkeys SET name = ? WHERE id = ? AND user_id = ?`,
		name, id, userID))

	return n == 1, err
}

// ChallengeSpent reports whether a challenge was answered already.
func (s *Store) ChallengeSpent(ctx context.Context, challenge string) (bool, error) {
	return database.Value[bool](s.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM passkey_challenges WHERE challenge = ?)`, challenge))
}

// SpendChallenge records a challenge as answered and reports whether it was the first time.
// Expired ones are swept on the way.
func (s *Store) SpendChallenge(ctx context.Context, challenge string, expires time.Time) (bool, error) {
	if _, err := s.Exec(ctx, `DELETE FROM passkey_challenges WHERE expires_at < ?`, time.Now().UTC()); err != nil {
		return false, err
	}

	n, err := database.Affected(s.Exec(ctx, `
		INSERT INTO passkey_challenges (challenge, expires_at)
		VALUES (?, ?)
		ON CONFLICT DO NOTHING`, challenge, expires))

	return n == 1, err
}
