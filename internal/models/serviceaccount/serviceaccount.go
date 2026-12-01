// Package serviceaccount is a project's account for automation, CI pushing packages, and its tokens.
package serviceaccount

import (
	"strings"
	"time"
)

// TokenPrefix starts every service account token, which is how the API tells one from a session token.
const TokenPrefix = "pkgyard_sa_"

// IsToken reports whether a bearer credential is a service account token.
func IsToken(raw string) bool { return strings.HasPrefix(raw, TokenPrefix) }

// ServiceAccount belongs to one project with one of its roles. Its id is the id of its users row.
// Role and CreatedBy (the creator's email) come from joins.
type ServiceAccount struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	RoleID      string    `json:"role_id"`
	Role        string    `json:"role"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	Tokens      []*Token  `json:"tokens"`
}

// Token is a bearer token of a service account. The secret is shown once at creation and only its hash is stored.
// CreatedBy is the creator's email.
type Token struct {
	ID         string     `json:"id"`
	AccountID  string     `json:"-"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// Credential is what a presented token resolves to: the token and the account with its project.
type Credential struct {
	TokenID     string
	ExpiresAt   time.Time
	LastUsedAt  *time.Time
	AccountID   string
	AccountName string
	ProjectID   string
	ProjectName string
}

// Label is how the account is named where a person's email would be: the audit trail, created_by of what it makes.
func Label(project, name string) string { return "service:" + project + "/" + name }
