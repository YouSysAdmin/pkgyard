package env

import "fmt"

// RateLimitConfig caps what one client may send in a minute: the unauthenticated entry points per address and what
// an account may ask for.
type RateLimitConfig struct {
	LoginPerMinute int `mapstructure:"login_per_minute"`

	// ActionsPerMinute bounds the actions one account starts (tokens, rebuilds).
	ActionsPerMinute int `mapstructure:"actions_per_minute"`

	// TokenFailuresPerMinute bounds the refused credentials one address sends to the repositories, past it a
	// private repository answers 429 to that address until the minute is over.
	TokenFailuresPerMinute int `mapstructure:"token_failures_per_minute"`
}

// LimitsConfig bounds the size of what a request may carry.
type LimitsConfig struct {
	// JSONBody caps a JSON request body on the HTTP API, in bytes. Uploads are bounded by Upload.
	JSONBody int `mapstructure:"json_body"`

	// Upload caps one uploaded package, in bytes.
	Upload int64 `mapstructure:"upload"`
}

// The limits a loaded Config carries unless set, and what a Config built in code (tests) gets for a zero.
const (
	DefaultJSONBody = 1 << 20
	DefaultUpload   = 2 << 30
)

// JSONBodyBytes and UploadBytes answer the limit, or its default for a zero, so a Config built in code bounds like a
// loaded one. Validate refuses a zero in a loaded file.
func (l LimitsConfig) JSONBodyBytes() int {
	return orDefault(l.JSONBody, DefaultJSONBody)
}

func (l LimitsConfig) UploadBytes() int64 {
	if l.Upload > 0 {
		return l.Upload
	}

	return DefaultUpload
}

// MaxHTTPBody is what the HTTP listener buffers at all. Package uploads stream past it.
const MaxHTTPBody = 64 << 20

func (l LimitsConfig) validate() []string {
	var errs []string
	if l.JSONBody < 4<<10 || l.JSONBody > MaxHTTPBody {
		errs = append(errs, fmt.Sprintf("limits.json_body must be %d to %d bytes", 4<<10, MaxHTTPBody))
	}

	if l.Upload < 1<<20 {
		errs = append(errs, "limits.upload must be at least 1 MiB")
	}

	return errs
}

func orDefault(v, def int) int {
	if v > 0 {
		return v
	}

	return def
}
