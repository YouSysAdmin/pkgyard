// Package passkey is a WebAuthn credential held as a second factor: the credential id, the stored credential with its
// public key, and the name an account gave it.
package passkey

import "time"

// Passkey is one enrolled authenticator. Credential is the library's JSON, a public key and a sign
// counter, so it is stored as is.
type Passkey struct {
	ID           string     `json:"id"`
	UserID       string     `json:"-"`
	CredentialID string     `json:"credential_id"`
	Name         string     `json:"name"`
	Credential   string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at,omitempty"`
}
