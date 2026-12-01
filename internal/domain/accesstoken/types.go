package accesstoken

import tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"

// Requests.

// createInput makes a token. Repo limits it to one repository of the project, ExpiresInDays zero never expires.
type createInput struct {
	Name          string `json:"name"            validate:"required,slug"`
	Repo          string `json:"repo"            validate:"max=64"`
	Permission    string `json:"permission"      validate:"required,oneof=read write delete"`
	ExpiresInDays int    `json:"expires_in_days" validate:"min=0,max=3650"`
}

// Responses.

// ListResponse is the project's tokens, without their secrets.
type ListResponse struct {
	Tokens []*tokenmodel.Token `json:"tokens"`
}

// CreateResponse is a new token with its secret, the one time the secret is shown.
type CreateResponse struct {
	Token  *tokenmodel.Token `json:"token"`
	Secret string            `json:"secret"`
}
