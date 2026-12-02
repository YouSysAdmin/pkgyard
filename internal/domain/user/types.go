package user

import usermodel "github.com/yousysadmin/pkgyard/internal/models/user"

// Requests.

// createInput takes the role, member when it is left out.
type createInput struct {
	Email    string `json:"email"    validate:"required,email,max=254" normalize:"normalize"`
	Password string `json:"password" validate:"required,min=12,max=256"`
	Role     string `json:"role"     validate:"omitempty,oneof=admin member"`
}

type updateInput struct {
	Email    *string `json:"email"    validate:"omitempty,email,max=254" normalize:"normalize"`
	Password *string `json:"password" validate:"omitempty,min=12,max=256"`
	Role     *string `json:"role"     validate:"omitempty,oneof=admin member"`
	Disabled *bool   `json:"disabled"`

	// ResetSecondFactor removes the account's authenticator, passkeys and recovery codes,
	// for a person who lost all of them.
	ResetSecondFactor bool `json:"reset_second_factor"`
}

// Responses.

// ListResponse is every account.
type ListResponse struct {
	Users []*usermodel.User `json:"users"`
}

// GetResponse is one account.
type GetResponse struct {
	User *usermodel.User `json:"user"`
}
