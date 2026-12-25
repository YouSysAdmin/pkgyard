package user

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Store persists accounts.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const userSelect = `
SELECT
	id, email, password_hash, role, disabled, account_type, totp_secret, totp_enabled,
	created_at, last_login_at,
	(SELECT COUNT(*) FROM passkeys p WHERE p.user_id = users.id)
FROM users`

func scanUser(row database.Scanner) (*usermodel.User, error) {
	var u usermodel.User
	err := row.Scan(
		&u.ID, &u.Email, database.Str(&u.PasswordHash), &u.Role, &u.Disabled, &u.AccountType,
		database.Str(&u.TOTPSecret), &u.TOTPEnabled,
		&u.CreatedAt, database.Time(&u.LastLoginAt),
		&u.Passkeys)
	if err != nil {
		return nil, err
	}

	u.Normalize()

	return &u, nil
}

// Get fetches a person's account by email, (nil, nil) when missing. A service account has no email and is never
// found here, so no sign-in reaches one.
func (s *Store) Get(ctx context.Context, email string) (*usermodel.User, error) {
	return database.One(s.QueryRow(ctx, userSelect+`
		WHERE email = ?
			AND account_type <> 'service'`,
		email), scanUser)
}

// GetByID fetches by id, (nil, nil) when missing.
func (s *Store) GetByID(ctx context.Context, id string) (*usermodel.User, error) {
	return database.One(s.QueryRow(ctx, userSelect+` WHERE id = ?`, id), scanUser)
}

// Put upserts by id. The second factor columns are left alone, they change only through
// SetTOTP and the factor methods below.
func (s *Store) Put(ctx context.Context, u *usermodel.User) error {
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}

	u.Normalize()

	_, err := s.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, role, disabled, account_type, created_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			email = excluded.email,
			password_hash = excluded.password_hash,
			role = excluded.role,
			disabled = excluded.disabled,
			account_type = excluded.account_type`,
		u.ID, u.Email, database.NullStr(u.PasswordHash), u.Role, u.Disabled, u.AccountType, u.CreatedAt,
		database.NullTime(u.LastLoginAt))

	return err
}

// List returns every person's account, service accounts are listed by their projects.
func (s *Store) List(ctx context.Context) ([]*usermodel.User, error) {
	return database.List(ctx, s, scanUser, userSelect+`
		WHERE account_type <> 'service'
		ORDER BY email`)
}

// Delete removes an account and, through the cascade, its sessions.
func (s *Store) Delete(ctx context.Context, id string) error {
	var n int64
	err := s.InTx(ctx, func(tx *database.Tx) error {
		if err := keepAdmin(ctx, tx, id); err != nil {
			return err
		}

		// The account's projects are locked as a change of their owners locks them, in one order for everyone, so an
		// owner stepping down at this moment is waited for.
		_, err := tx.Exec(ctx, `
			SELECT 1
			FROM projects
			WHERE id IN (SELECT project_id FROM project_members WHERE user_id = ?)
			ORDER BY id
			FOR NO KEY UPDATE`, id)
		if err != nil {
			return err
		}

		// Memberships go with the account, so a project's last owner is refused.
		n, err = database.Affected(tx.Exec(ctx, `
			DELETE FROM users
			WHERE id = ? AND NOT EXISTS (
				SELECT 1
				FROM project_members m
				WHERE m.user_id = users.id
					AND m.owner
					AND NOT EXISTS (
						SELECT 1
						FROM project_members o
						WHERE o.project_id = m.project_id AND o.owner AND o.user_id <> m.user_id))`, id))

		return err
	})
	if err != nil || n > 0 {
		return err
	}

	u, err := s.GetByID(ctx, id)
	if err != nil || u == nil {
		return err
	}

	return ErrSoleOwner
}

// ErrLastAdmin refuses leaving the platform without an administrator who can sign in.
var ErrLastAdmin = errors.New("the account is the last administrator, make someone else one first")

// ErrSoleOwner refuses deleting the account that is the last owner of a project.
var ErrSoleOwner = errors.New("the account is the last owner of a project, make someone else an owner first")

// Count is how many accounts exist, which decides whether bootstrap runs.
func (s *Store) Count(ctx context.Context) (int, error) {
	return database.Value[int](s.QueryRow(ctx, `SELECT COUNT(*) FROM users`))
}

// TouchLastLogin records a sign-in and nothing else, so it cannot write back a role or a disabled flag
// read before an administrator changed them.
func (s *Store) TouchLastLogin(ctx context.Context, id string, at time.Time) error {
	_, err := s.Exec(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, at, id)

	return err
}

// SetPassword replaces the password hash alone.
func (s *Store) SetPassword(ctx context.Context, id, hash string) error {
	_, err := s.Exec(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)

	return err
}

// SetRole changes the role alone, to what the identity provider says it is. An administrator changes it by Update.
func (s *Store) SetRole(ctx context.Context, id, role string) error {
	_, err := s.Exec(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)

	return err
}

// keepAdmin refuses with ErrLastAdmin when the account is the only administrator who can sign in, and holds who is one
// until tx ends: two administrators taking each other's role away each change the other's row, and would each still see
// themselves as the one who stays.
func keepAdmin(ctx context.Context, tx *database.Tx, id string) error {
	if _, err := tx.Exec(ctx, `
		SELECT 1
		FROM users
		WHERE role = 'admin' AND NOT disabled
		ORDER BY id
		FOR NO KEY UPDATE`); err != nil {
		return err
	}

	last, err := database.Value[bool](tx.QueryRow(ctx, `
		SELECT role = 'admin' AND NOT disabled AND NOT EXISTS (
			SELECT 1 FROM users o WHERE o.role = 'admin' AND NOT o.disabled AND o.id <> users.id)
		FROM users
		WHERE id = ?`, id))
	if err == nil && last {
		return ErrLastAdmin
	}

	return err
}

// Update writes what ch changes of an account and leaves the rest as the row has it now, so a new email does not
// enable an account disabled meanwhile. ErrLastAdmin refuses leaving no administrator who can sign in.
func (s *Store) Update(ctx context.Context, id string, ch store.UserChange) error {
	removes := (ch.Role != nil && *ch.Role != usermodel.RoleAdmin) || (ch.Disabled != nil && *ch.Disabled)

	return s.InTx(ctx, func(tx *database.Tx) error {
		if removes {
			if err := keepAdmin(ctx, tx, id); err != nil {
				return err
			}
		}

		_, err := tx.Exec(ctx, `
			UPDATE users
			SET email = COALESCE(?, email),
				role = COALESCE(?, role),
				disabled = COALESCE(?, disabled)
			WHERE id = ?`, ch.Email, ch.Role, ch.Disabled, id)

		return err
	})
}

// SetTOTP stores the sealed secret and whether it is in use. A new secret starts its steps afresh,
// the same one keeps the last step spent, so the code that enabled it cannot sign in.
func (s *Store) SetTOTP(ctx context.Context, id, secret string, enabled bool) error {
	_, err := s.Exec(ctx, `
		UPDATE users SET
			totp_enabled = ?,
			totp_step = CASE WHEN totp_secret IS DISTINCT FROM ? THEN 0 ELSE totp_step END,
			totp_secret = ?
		WHERE id = ?`,
		enabled, database.NullStr(secret), database.NullStr(secret), id)

	return err
}

// ClaimTOTPStep records step as used and reports whether it was new. One conditional UPDATE,
// so two submissions of a code cannot both win.
func (s *Store) ClaimTOTPStep(ctx context.Context, id string, step int64) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `UPDATE users SET totp_step = ? WHERE id = ? AND totp_step < ?`,
		step, id, step))

	return n == 1, err
}

// TakeFactorAttempt counts one attempt at the second factor BEFORE the code is checked, and reports whether
// it may be checked at all. One statement, so requests in flight together cannot all pass a lock read earlier:
// the attempt that reaches maxFailures sets the lock, and every later one finds it.
// A lock that has run out starts the count again. A right code clears it with ClearFactorFailures.
func (s *Store) TakeFactorAttempt(ctx context.Context, id string, maxFailures int, lockout time.Duration) (bool, error) {
	now := time.Now().UTC()
	var n int
	err := s.QueryRow(ctx, `
		UPDATE users SET
			factor_failures = CASE WHEN factor_locked_until IS NOT NULL THEN 1 ELSE factor_failures + 1 END,
			factor_locked_until = CASE
				WHEN (CASE WHEN factor_locked_until IS NOT NULL THEN 1 ELSE factor_failures + 1 END) >= ?
					THEN ?::timestamptz
				ELSE NULL END
		WHERE id = ?
			AND (factor_locked_until IS NULL OR factor_locked_until <= ?)
		RETURNING factor_failures`,
		maxFailures, now.Add(lockout), id, now).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	return err == nil, err
}

// ClearFactorFailures forgets the count and any lock.
func (s *Store) ClearFactorFailures(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `UPDATE users SET factor_failures = 0, factor_locked_until = NULL WHERE id = ?`, id)

	return err
}

// ReplaceRecoveryCodes swaps the account's codes for hashes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, id string, hashes []string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		return ReplaceRecoveryCodesTx(ctx, tx, id, hashes)
	})
}

// RemoveFactor removes one of the account's passkeys, or the authenticator when passkeyID is empty, under the
// account's row lock, so two removals at once see each other. With keepOne it refuses to leave no factor, and the
// recovery codes go with the last one. It reports false when there was no such factor.
func (s *Store) RemoveFactor(ctx context.Context, userID, passkeyID string, keepOne bool) (bool, error) {
	removed := false
	err := s.InTx(ctx, func(tx *database.Tx) error {
		var totp bool
		var passkeys int
		if err := tx.QueryRow(ctx, `
			SELECT u.totp_enabled, (SELECT COUNT(*) FROM passkeys WHERE user_id = u.id) FROM users u WHERE u.id = ?
			FOR UPDATE`, userID).Scan(&totp, &passkeys); err != nil {
			return err
		}

		if passkeyID != "" {
			n, err := database.Affected(tx.Exec(ctx, `DELETE FROM passkeys WHERE id = ? AND user_id = ?`, passkeyID,
				userID))
			if err != nil || n == 0 {
				return err
			}

			passkeys--
		} else {
			if !totp {
				return nil
			}

			if _, err := tx.Exec(ctx, `
				UPDATE users SET totp_enabled = FALSE, totp_secret = NULL, totp_step = 0 WHERE id = ?`,
				userID); err != nil {
				return err
			}

			totp = false
		}

		if keepOne && passkeys == 0 && !totp {
			return usermodel.ErrLastFactor
		}

		removed = true
		if passkeys > 0 || totp {
			return nil
		}

		return ReplaceRecoveryCodesTx(ctx, tx, userID, nil)
	})

	return removed && err == nil, err
}

// ReplaceRecoveryCodesTx is ReplaceRecoveryCodes in a transaction of the caller's.
func ReplaceRecoveryCodesTx(ctx context.Context, tx *database.Tx, id string, hashes []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, id); err != nil {
		return err
	}

	for _, h := range hashes {
		if _, err := tx.Exec(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, id, h); err != nil {
			return err
		}
	}

	return nil
}

// EnableTOTP puts the authenticator in use, with the recovery codes of a first factor in the same transaction,
// nil keeping those the account holds.
func (s *Store) EnableTOTP(ctx context.Context, id, secret string, recovery []string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE users SET
				totp_enabled = TRUE,
				totp_step = CASE WHEN totp_secret IS DISTINCT FROM ? THEN 0 ELSE totp_step END,
				totp_secret = ?
			WHERE id = ?`,
			database.NullStr(secret), database.NullStr(secret), id); err != nil {
			return err
		}

		if recovery == nil {
			return nil
		}

		return ReplaceRecoveryCodesTx(ctx, tx, id, recovery)
	})
}

// ClaimRecoveryCode spends the code with hash, reporting whether there was one to spend.
func (s *Store) ClaimRecoveryCode(ctx context.Context, id, hash string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?`,
		id, hash))

	return n == 1, err
}

// RemainingRecoveryCodes is how many unspent codes the account holds.
func (s *Store) RemainingRecoveryCodes(ctx context.Context, id string) (int, error) {
	return database.Value[int](s.QueryRow(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`, id))
}

// ResetSecondFactor removes every second factor of the account: the authenticator, the passkeys and the recovery codes.
func (s *Store) ResetSecondFactor(ctx context.Context, id string) error {
	return s.InTx(ctx, func(tx *database.Tx) error {
		for _, q := range []string{
			`
			UPDATE users SET
				totp_secret = NULL,
				totp_enabled = FALSE,
				totp_step = 0,
				factor_failures = 0,
				factor_locked_until = NULL
			WHERE id = ?`,
			`DELETE FROM passkeys WHERE user_id = ?`,
			`DELETE FROM recovery_codes WHERE user_id = ?`,
		} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}

		return nil
	})
}

// GetByIdentity finds the account an identity provider subject is linked to, (nil, nil) when none is.
func (s *Store) GetByIdentity(ctx context.Context, issuer, subject string) (*usermodel.User, error) {
	return database.One(s.QueryRow(ctx, userSelect+`
		WHERE id = (SELECT user_id FROM oidc_identities WHERE issuer = ? AND subject = ?)`, issuer, subject),
		scanUser)
}

// HasIdentity reports whether the account is linked to a subject at issuer.
func (s *Store) HasIdentity(ctx context.Context, issuer, userID string) (bool, error) {
	var n int
	err := s.QueryRow(ctx, `SELECT count(*) FROM oidc_identities WHERE issuer = ? AND user_id = ?`, issuer, userID).
		Scan(&n)

	return n > 0, err
}

// LinkIdentity records that subject at issuer signs in as the account, or refreshes the link.
func (s *Store) LinkIdentity(ctx context.Context, issuer, subject, userID, email string) error {
	now := time.Now().UTC()
	_, err := s.Exec(ctx, `
		INSERT INTO oidc_identities (issuer, subject, user_id, email, created_at, last_seen)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (issuer, subject) DO UPDATE SET
			user_id = excluded.user_id,
			email = excluded.email,
			last_seen = excluded.last_seen`,
		issuer, subject, userID, email, now, now)

	return err
}
