package env

import (
	"time"
)

// AuthConfig governs sessions and the bootstrap account.
type AuthConfig struct {
	JWTSecret string `mapstructure:"jwt_secret" secret:"hide"`

	// ConsoleSessionTTL and CLISessionTTL are the whole life of a session from its sign-in, never extended by use.
	ConsoleSessionTTL time.Duration `mapstructure:"console_session_ttl"`
	CLISessionTTL     time.Duration `mapstructure:"cli_session_ttl"`

	// BootstrapEmail and BootstrapPassword create the first admin on an installation with no users.
	// Ignored once any user exists.
	BootstrapEmail    string `mapstructure:"bootstrap_email"`
	BootstrapPassword string `mapstructure:"bootstrap_password" secret:"hide"`

	// RequireSecondFactor holds a local account without a second factor to enrolling
	// one before it may do anything else.
	RequireSecondFactor bool `mapstructure:"require_second_factor"`

	// ServiceTokenMaxDays is the longest a service account token may be made to last, zero is the default.
	ServiceTokenMaxDays int `mapstructure:"service_token_max_days"`

	// OIDC is single sign-on through one identity provider, off while Issuer is empty.
	OIDC OIDCConfig `mapstructure:"oidc"`
}

// Service account token lifetimes in days: what a token gets when none is asked for, and the default bound.
const (
	DefaultServiceTokenDays    = 90
	DefaultServiceTokenMaxDays = 365
)

// ServiceTokenDays is the longest a service account token may last, the default for a zero.
func (a AuthConfig) ServiceTokenDays() int {
	return orDefault(a.ServiceTokenMaxDays, DefaultServiceTokenMaxDays)
}

// OIDCConfig is the identity provider the console offers beside the password.
// Its accounts sign in there and keep no password or second factor here.
type OIDCConfig struct {
	Name                 string   `mapstructure:"name"`
	Issuer               string   `mapstructure:"issuer"`
	ClientID             string   `mapstructure:"client_id"`
	ClientSecret         string   `mapstructure:"client_secret" secret:"hide"`
	Scopes               []string `mapstructure:"scopes"`
	RequireEmailVerified bool     `mapstructure:"require_email_verified"`
	AllowedDomains       []string `mapstructure:"allowed_domains"`
	AllowedEmails        []string `mapstructure:"allowed_emails"`
	AllowedGroups        []string `mapstructure:"allowed_groups"`
	GroupsClaim          string   `mapstructure:"groups_claim"`
	AutoRegister         bool     `mapstructure:"auto_register"`
	DefaultRole          string   `mapstructure:"default_role"`
	AdminGroups          []string `mapstructure:"admin_groups"`
}

// Enabled reports whether a provider is configured.
func (o OIDCConfig) Enabled() bool { return o.Issuer != "" }
