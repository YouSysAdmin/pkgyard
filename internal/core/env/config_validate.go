package env

import (
	"errors"
	"io/fs"
	"net/netip"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/tlsutils"
)

func (c *Config) validateTLS() []string {
	t := c.Server.TLS
	switch t.Mode {
	case "", tlsutils.ModeNone:
		return nil
	case tlsutils.ModeManual:
		if t.Cert == "" || t.Key == "" {
			return []string{"server.tls.mode manual needs server.tls.cert and server.tls.key"}
		}
	case tlsutils.ModeSelf, tlsutils.ModeACME:
		if len(c.TLSHosts()) == 0 {
			return []string{"server.tls.mode " + t.Mode + " needs server.tls.hosts or a server.public_url with a host"}
		}
	default:
		return []string{"server.tls.mode must be one of " + strings.Join(tlsutils.Modes, ", ")}
	}

	if !strings.HasPrefix(c.Server.PublicURL, "https://") {
		return []string{"server.public_url must be an https URL when server.tls.mode is set"}
	}

	return nil
}

// isMissingFile is a config file that is not there. One that is there and cannot be read is an error,
// never a quiet boot on defaults.
func isMissingFile(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

// validateProxies checks a list of trusted proxies, each an address or a CIDR range.
func validateProxies(key string, list []string) []string {
	var errs []string
	for _, p := range list {
		if prefix, err := netip.ParsePrefix(p); err == nil {
			// A range of everything would let any client name its own address.
			if prefix.Bits() == 0 {
				errs = append(errs, key+": "+p+" trusts every address, name the proxies")
			}
		} else if _, err := netip.ParseAddr(p); err != nil {
			errs = append(errs, key+": "+p+" is neither an address nor a CIDR range")
		}
	}

	return errs
}

// Validate refuses a boot that would fail later.
func (c *Config) Validate() error {
	var errs []string

	for _, d := range []struct {
		key string
		v   time.Duration
	}{
		{"retention.sessions", c.Retention.Sessions}, {"retention.audit", c.Retention.Audit},
	} {
		if d.v < 0 {
			errs = append(errs, d.key+" must not be negative")
		}
	}

	if c.Retention.BlobCollect < 10*time.Minute || c.Retention.BlobGrace < 10*time.Minute {
		errs = append(errs, "retention.blob_collect and retention.blob_grace must be 10m at least")
	}

	if c.Server.ReadTimeout < time.Minute {
		errs = append(errs, "server.read_timeout must be at least 1m")
	}

	if c.Signing.Algorithm != "rsa4096" && c.Signing.Algorithm != "ed25519" {
		errs = append(errs, "signing.algorithm must be rsa4096 or ed25519")
	}

	if _, err := c.Outbound.NamedProxies(); err != nil {
		errs = append(errs, err.Error())
	}

	if c.Mirror.UpstreamTimeout < time.Second || c.Mirror.UpstreamTimeout > 10*time.Minute {
		errs = append(errs, "mirror.upstream_timeout must be 1s to 10m")
	}

	if c.Mirror.DownloadTimeout < time.Minute || c.Mirror.DownloadTimeout > 24*time.Hour {
		errs = append(errs, "mirror.download_timeout must be 1m to 24h")
	}

	if c.Mirror.MaxCacheSize < 0 || c.Mirror.UnusedAfter < 0 {
		errs = append(errs, "mirror.max_cache_size and mirror.unused_after must not be negative")
	}

	if c.Webhooks.Timeout < time.Second || c.Webhooks.Timeout > time.Minute {
		errs = append(errs, "webhooks.timeout must be 1s to 1m")
	}

	if c.Publish.Debounce < 0 || c.Publish.Debounce > time.Minute {
		errs = append(errs, "publish.debounce must be 0 to 1m")
	}

	if c.Database.DSN == "" {
		errs = append(errs, "database.dsn is required")
	}

	if len(c.Database.ReplicaDSNs) > 0 && (c.Database.ReplicaMaxLag <= 0 || c.Database.ReplicaCheckInterval <= 0) {
		errs = append(errs, "database.replica_max_lag and database.replica_check_interval must be above zero")
	}

	if len(c.Auth.JWTSecret) < 32 {
		errs = append(errs, "auth.jwt_secret must be at least 32 characters")
	}

	if c.Auth.ConsoleSessionTTL < time.Minute || c.Auth.CLISessionTTL < time.Minute {
		errs = append(errs, "auth.console_session_ttl and auth.cli_session_ttl must be at least a minute")
	}

	if c.Auth.ServiceTokenMaxDays < 0 {
		errs = append(errs, "auth.service_token_max_days must not be negative, zero is the default")
	}

	if len(c.Crypto.EncryptionKey) < 32 {
		errs = append(errs, "crypto.encryption_key must be at least 32 characters")
	}

	switch c.Storage.Backend {
	case "fs":
	case "s3":
		if c.Storage.S3.Bucket == "" {
			errs = append(errs, "storage.s3.bucket is required with storage.backend s3")
		}

		if c.Storage.S3.Redirect && (c.Storage.S3.RedirectTTL < time.Minute || c.Storage.S3.RedirectTTL > 7*24*time.Hour) {
			errs = append(errs, "storage.s3.redirect_ttl must be 1m to 7 days")
		}
	default:
		errs = append(errs, "storage.backend must be fs or s3")
	}

	if o := c.Auth.OIDC; o.Enabled() {
		if o.ClientID == "" {
			errs = append(errs, "auth.oidc.client_id is required with auth.oidc.issuer")
		}

		if o.ClientSecret == "" {
			errs = append(errs, "auth.oidc.client_secret is required with auth.oidc.issuer")
		}

		if !strings.HasPrefix(c.Server.PublicURL, "http") {
			errs = append(errs, "auth.oidc needs server.public_url, the redirect URI is built from it")
		}

		switch o.DefaultRole {
		case "admin", "member":
		default:
			errs = append(errs, "auth.oidc.default_role must be admin or member")
		}
	}

	errs = append(errs, c.validateTLS()...)

	errs = append(errs, validateProxies("server.trusted_proxies", c.Server.TrustedProxies)...)

	if c.RateLimit.LoginPerMinute <= 0 || c.RateLimit.ActionsPerMinute <= 0 {
		errs = append(errs, "ratelimit.login_per_minute and ratelimit.actions_per_minute must be above zero")
	}

	errs = append(errs, c.Limits.validate()...)

	if c.Database.MaxOpenConns < 0 || c.Database.MaxIdleConns < 0 || c.Database.MaxLifetime < 0 {
		errs = append(errs, "database.max_open_conns, max_idle_conns and max_lifetime must not be negative")
	}

	if (c.Auth.BootstrapEmail == "") != (c.Auth.BootstrapPassword == "") {
		errs = append(errs, "auth.bootstrap_email and auth.bootstrap_password go together")
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, ", "))
	}

	return nil
}
