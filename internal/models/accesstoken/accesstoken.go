// Package accesstoken is a token that reads a project's repositories, or one of them, with write uploads to them
// and with delete deletes from them too, as it is stored. Only the hash of its secret is kept.
package accesstoken

import (
	"strings"
	"time"
)

// TokenPrefix starts every access token, which is how a credential is told from a session or a service account
// token.
const TokenPrefix = "pkgyard_at_"

// IsToken reports whether a credential is an access token.
func IsToken(raw string) bool { return strings.HasPrefix(raw, TokenPrefix) }

// Permission is what a token may do.
type Permission string

// The permissions: read the repositories, read and upload to them, or read, upload and delete.
const (
	Read   Permission = "read"
	Write  Permission = "write"
	Delete Permission = "delete"
)

// Token is an access token. RepoID empty reaches every repository of the project. Repo and CreatedBy (an email)
// come from joins.
type Token struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	RepoID     string     `json:"repo_id,omitempty"`
	Repo       string     `json:"repo,omitempty"`
	Name       string     `json:"name"`
	Permission Permission `json:"permission"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// Credential is what a presented token resolves to.
type Credential struct {
	TokenID     string
	Name        string
	Permission  Permission
	ProjectID   string
	ProjectName string
	RepoID      string
	LastUsedAt  *time.Time

	// CreatedBy is the account that made the token, empty once it is deleted.
	CreatedBy string
}

// Label is how a token is named where a person's email would be: the audit trail, who uploaded a package.
func Label(project, name string) string { return "token:" + project + "/" + name }
