// Package session is one sign-in to the console or the CLI. The row is what makes a session JWT live: signing out or
// revoking deletes it, and every request checks it is still there.
package session

import "time"

// UnusedAgent is the user agent of a CLI token made in the console until the CLI first uses it and the session
// takes the CLI's own, which names the machine.
const UnusedAgent = "pkgyard-cli (not used yet)"

// Session is the row a session JWT names through its jti, which is what makes a token revocable before it expires.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	UserAgent  string    `json:"user_agent"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Revoked    bool      `json:"revoked"`

	// Current marks the session making the request, filled on read.
	Current bool `json:"current,omitzero"`
}
