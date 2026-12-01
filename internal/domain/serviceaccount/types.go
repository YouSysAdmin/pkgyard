package serviceaccount

import (
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
)

// Requests.

// accountInput creates a service account. Role is one of the project's roles, by id or name.
type accountInput struct {
	Name        string `json:"name"        validate:"required,slug,max=60" normalize:"trim"`
	Description string `json:"description" validate:"max=500"              normalize:"trim"`
	Role        string `json:"role"        validate:"required,max=60"      normalize:"trim"`
}

// accountUpdate changes the fields it names.
type accountUpdate struct {
	Description *string `json:"description" validate:"omitempty,max=500"`
	Role        *string `json:"role"        validate:"omitempty,min=1,max=60"`
}

// tokenInput makes a token. ExpiresInDays zero is DefaultTokenDays, more than auth.service_token_max_days is
// refused.
type tokenInput struct {
	Name          string `json:"name"            validate:"required,min=1,max=60" normalize:"trim"`
	ExpiresInDays int    `json:"expires_in_days" validate:"min=0"`
}

// Responses.

// ListResponse is a project's service accounts.
type ListResponse struct {
	ServiceAccounts []*samodel.ServiceAccount `json:"service_accounts"`
}

// GetResponse is one service account.
type GetResponse struct {
	ServiceAccount *samodel.ServiceAccount `json:"service_account"`
}

// TokenResponse is a new token with its secret, the one time the secret is shown.
type TokenResponse struct {
	Token  *samodel.Token `json:"token"`
	Secret string         `json:"secret"`
}
