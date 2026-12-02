package session

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
)

// Store persists sessions.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const sessionSelect = `
SELECT id, user_id, user_agent, ip, created_at, last_seen_at, expires_at, revoked
FROM sessions`

func scanSession(row database.Scanner) (*sessmodel.Session, error) {
	var s sessmodel.Session
	err := row.Scan(&s.ID, &s.UserID, &s.UserAgent, &s.IP, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &s.Revoked)
	if err != nil {
		return nil, err
	}

	return &s, nil
}

// Put inserts a session.
func (s *Store) Put(ctx context.Context, sess *sessmodel.Session) error {
	_, err := s.Exec(ctx, `
		INSERT INTO sessions (id, user_id, user_agent, ip, created_at, last_seen_at, expires_at, revoked)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			last_seen_at = excluded.last_seen_at,
			revoked = excluded.revoked`,
		sess.ID, sess.UserID, sess.UserAgent, sess.IP, sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt, sess.Revoked)

	return err
}

// Live reports whether the session exists for the user, is not revoked and has not expired.
func (s *Store) Live(ctx context.Context, id, userID string, now time.Time) (bool, error) {
	return database.Value[bool](s.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM sessions
			WHERE id = ? AND user_id = ? AND NOT revoked AND expires_at > ?
		)`, id, userID, now))
}

// touchEvery is how often a busy session's last use is written.
const touchEvery = time.Minute

// Touch records activity, at most once per touchEvery. A session made for a client that had not called yet, a CLI
// token minted in the console, takes the agent and address of its first request, so it is named for the machine
// using it.
func (s *Store) Touch(ctx context.Context, id string, now time.Time, agent, ip string) error {
	_, err := s.Exec(ctx, `
		UPDATE sessions SET
			last_seen_at = ?,
			user_agent = CASE WHEN user_agent = ? THEN ? ELSE user_agent END,
			ip = CASE WHEN user_agent = ? THEN ? ELSE ip END
		WHERE id = ?
			AND (last_seen_at < ? OR user_agent = ?)`,
		now, sessmodel.UnusedAgent, agent, sessmodel.UnusedAgent, ip, id, now.Add(-touchEvery), sessmodel.UnusedAgent)

	return err
}

// Revoke ends one session of a user. False when no live row matched.
func (s *Store) Revoke(ctx context.Context, userID, id string) (bool, error) {
	n, err := database.Affected(s.Exec(ctx,
		`UPDATE sessions SET revoked = TRUE WHERE id = ? AND user_id = ? AND NOT revoked`, id, userID))

	return n > 0, err
}

// RevokeAll ends every session of a user.
func (s *Store) RevokeAll(ctx context.Context, userID string) (int, error) {
	n, err := database.Affected(s.Exec(ctx,
		`UPDATE sessions SET revoked = TRUE WHERE user_id = ? AND NOT revoked`, userID))

	return int(n), err
}

// ListForUser returns the live sessions of a user.
func (s *Store) ListForUser(ctx context.Context, userID string, now time.Time) ([]*sessmodel.Session, error) {
	return database.List(ctx, s, scanSession, sessionSelect+`
		WHERE user_id = ? AND NOT revoked AND expires_at > ?
		ORDER BY last_seen_at DESC`, userID, now)
}

// DeleteExpired removes rows nobody can use anymore.
func (s *Store) DeleteExpired(ctx context.Context, before time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `DELETE FROM sessions WHERE expires_at < ? OR revoked`, before))

	return int(n), err
}
