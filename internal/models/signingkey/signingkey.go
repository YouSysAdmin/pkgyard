// Package signingkey is an OpenPGP key a project signs its repositories' indexes with, as it is stored. The secret
// is sealed and never part of the model a handler answers.
package signingkey

import "time"

// Key is a signing key. Repos is how many repositories sign with it, read with the row.
type Key struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Algorithm   string    `json:"algorithm"`
	Fingerprint string    `json:"fingerprint"`
	Identity    string    `json:"identity"`
	PublicKey   string    `json:"public_key"`
	CreatedBy   string    `json:"created_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	Repos       int       `json:"repos"`
}

// DefaultName is the key a repository is made with when it names none, made on first need.
const DefaultName = "default"
