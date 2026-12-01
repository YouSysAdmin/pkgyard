package auth

import (
	"time"

	passkeymodel "github.com/yousysadmin/pkgyard/internal/models/passkey"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Requests.

type loginInput struct {
	Email    string `json:"email"    validate:"required,email,max=254" normalize:"normalize"`
	Password string `json:"password" validate:"required,min=1,max=256"`
}

type changePasswordInput struct {
	Current string `json:"current_password" validate:"required,max=256"`
	New     string `json:"new_password"     validate:"required,min=12,max=256"`
}

type secondFactorInput struct {
	Code string `json:"code" validate:"required,max=64"`
}

type reauthInput struct {
	Password string `json:"password" validate:"required,max=256"`
}

type totpCodeInput struct {
	Code string `json:"code" validate:"required,max=16"`
}

type passkeyRenameInput struct {
	Name string `json:"name" validate:"required,max=60"`
}

// Responses.

// LoginResponse carries the token for callers that cannot keep a cookie, which is the CLI.
// With SecondFactor set the password was right and the sign-in waits for the second step, no session exists.
type LoginResponse struct {
	ExpiresAt    *time.Time       `json:"expires_at,omitempty"`
	User         *usermodel.User  `json:"user,omitempty"`
	SecondFactor *SecondFactorAsk `json:"second_factor,omitempty"`
}

// SecondFactorAsk is a sign-in waiting for its second step, held in a cookie of the browser alone.
type SecondFactorAsk struct {
	Methods   []string  `json:"methods"`
	ExpiresAt time.Time `json:"expires_at"`
}

// MeResponse is who is calling. SecondFactorRequired says the account must enrol a second factor before anything else
// is allowed. RecoveryCodes is how many unspent ones it holds, when it has a second factor.
type MeResponse struct {
	User                 *usermodel.User `json:"user"`
	SessionID            string          `json:"session_id"`
	SecondFactorRequired bool            `json:"second_factor_required"`
	RecoveryCodes        *int            `json:"recovery_codes,omitempty"`

	// Projects are those the user may switch to and what it may do in each.
	// An administrator holds every one as an owner.
	Projects []projectmodel.Access `json:"projects"`
}

// OptionsResponse is what the sign-in page offers.
type OptionsResponse struct {
	OIDC *OIDCOption `json:"oidc,omitempty"`
}

// OIDCOption is the single sign-on button.
type OIDCOption struct {
	Name     string `json:"name"`
	StartURL string `json:"start_url"`
}

// PendingResponse describes the sign-in waiting in the browser's cookie, for a page that arrives after single sign-on.
type PendingResponse struct {
	Email   string   `json:"email"`
	Methods []string `json:"methods"`
}

// TOTPSetupResponse is a fresh authenticator secret, not yet in use.
type TOTPSetupResponse struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
}

// TOTPStateResponse answers enabling and disabling. RecoveryCodes come with the account's
// first second factor, shown this once.
type TOTPStateResponse struct {
	TOTPEnabled   bool     `json:"totp_enabled"`
	RecoveryCodes []string `json:"recovery_codes,omitempty"`
}

// RecoveryCodesResponse is a fresh set, shown once.
type RecoveryCodesResponse struct {
	Codes []string `json:"codes"`
}

// PasskeyListResponse is the caller's passkeys.
type PasskeyListResponse struct {
	Passkeys []*passkeymodel.Passkey `json:"passkeys"`
}

// PasskeyResponse is one passkey, with recovery codes when it is the account's first second factor.
type PasskeyResponse struct {
	Passkey       *passkeymodel.Passkey `json:"passkey"`
	RecoveryCodes []string              `json:"recovery_codes,omitempty"`
}

// CLITokenResponse is a session for the CLI, made from the console.
type CLITokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SessionListResponse is the caller's sessions.
type SessionListResponse struct {
	Sessions []*sessmodel.Session `json:"sessions"`
}
