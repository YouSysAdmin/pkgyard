package signingkey

import keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"

// Requests.

// createInput makes a key, or with PrivateKey imports one.
type createInput struct {
	Name       string `json:"name"        validate:"required,slug"`
	Algorithm  string `json:"algorithm"   validate:"omitempty,oneof=rsa4096 ed25519"`
	PrivateKey string `json:"private_key" validate:"max=65536"`
}

// Responses.

// ListResponse is the project's keys.
type ListResponse struct {
	Keys []*keymodel.Key `json:"keys"`
}

// GetResponse is one key with its public half.
type GetResponse struct {
	Key *keymodel.Key `json:"key"`
}
