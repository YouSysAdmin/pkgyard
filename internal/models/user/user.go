// Package user is the console account record: email, role, account type (local, oidc or service), password hash and the
// second factor state.
package user

import (
	"cmp"
	"errors"
	"time"
)

// ErrLastFactor refuses removing the only second factor of an account that must keep one.
var ErrLastFactor = errors.New("the last second factor")

// Roles. Admin runs the platform, accounts, projects and the audit trail, and holds every permission
// in every project. Member gets what the projects it belongs to give it, nothing else.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Account types. A local account keeps its password and second factors here, an OIDC one signs
// in at the identity provider, which owns both. A service account is a project's automation: no password,
// no second factor, no console, only its tokens on /api/v1. AccountToken is never stored: it marks the user an
// access token stands for while its request runs.
const (
	AccountLocal   = "local"
	AccountOIDC    = "oidc"
	AccountService = "service"
	AccountToken   = "token"
)

// User is a console account.
type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"`
	Disabled     bool       `json:"disabled"`
	AccountType  string     `json:"account_type"`
	TOTPSecret   string     `json:"-"`
	TOTPEnabled  bool       `json:"totp_enabled"`
	CreatedAt    time.Time  `json:"created_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`

	// Passkeys is how many the account holds, read with the row.
	Passkeys int `json:"passkeys"`
}

// ManagesOwnCredentials reports whether the password and the second factors live here.
// The one place that asks, every gate calls it.
func (u *User) ManagesOwnCredentials() bool { return u.AccountType == AccountLocal }

// IsService reports a project's service account, which never signs, signs in or manages accounts.
func (u *User) IsService() bool { return u.AccountType == AccountService }

// HasSecondFactor reports whether a sign-in owes a second step.
func (u *User) HasSecondFactor() bool { return u.TOTPEnabled || u.Passkeys > 0 }

// SecondFactors names the methods the account can finish a sign-in with, in the order a client should offer them.
func (u *User) SecondFactors() []string {
	out := []string{}
	if u.Passkeys > 0 {
		out = append(out, "passkey")
	}

	if u.TOTPEnabled {
		out = append(out, "totp")
	}

	return out
}

// IsAdmin reports the admin role.
func (u *User) IsAdmin() bool { return u.Role == RoleAdmin }

// Normalize fills the defaults of a row written before they existed.
func (u *User) Normalize() {
	u.Role = cmp.Or(u.Role, RoleMember)

	u.AccountType = cmp.Or(u.AccountType, AccountLocal)
}
