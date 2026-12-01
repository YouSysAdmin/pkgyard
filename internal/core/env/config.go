package env

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/yousysadmin/pkgyard/internal/core/text"

	"github.com/yousysadmin/pkgyard/internal/core/tlsutils"
)

// ConsolePath is where the console is served and the prefix every absolute link into it is built from.
const ConsolePath = "/app"

// Config is what an operator can set: the YAML file merged with PKGYARD_* environment overrides.
type Config struct {
	// Source says where the values came from, for the boot log.
	Source string `mapstructure:"-"`

	Server    ServerConfig    `mapstructure:"server"`
	Database  DatabaseConfig  `mapstructure:"database"`
	Storage   StorageConfig   `mapstructure:"storage"`
	Auth      AuthConfig      `mapstructure:"auth"`
	Crypto    CryptoConfig    `mapstructure:"crypto"`
	Logging   LoggingConfig   `mapstructure:"logging"`
	Retention RetentionConfig `mapstructure:"retention"`
	RateLimit RateLimitConfig `mapstructure:"ratelimit"`
	Limits    LimitsConfig    `mapstructure:"limits"`
	Metrics   MetricsConfig   `mapstructure:"metrics"`
	Signing   SigningConfig   `mapstructure:"signing"`
	Publish   PublishConfig   `mapstructure:"publish"`
	Webhooks  WebhooksConfig  `mapstructure:"webhooks"`
	Mirror    MirrorConfig    `mapstructure:"mirror"`
	Outbound  OutboundConfig  `mapstructure:"outbound"`
}

// SigningConfig is how the keys a project gets are made: Algorithm is rsa4096, which every package manager reads,
// or ed25519.
type SigningConfig struct {
	Algorithm string `mapstructure:"algorithm"`
}

// PublishConfig paces the publisher: a dist's index is built once no package has come or gone for Debounce, so
// a CI job pushing twenty files builds it once.
type PublishConfig struct {
	Debounce time.Duration `mapstructure:"debounce"`
}

// WebhooksConfig is how a webhook delivery is made: Timeout bounds one try, AllowPrivate lets an endpoint resolve to a
// loopback, private or link-local address, which is refused otherwise so a webhook cannot reach the server's own
// network.
type WebhooksConfig struct {
	Timeout      time.Duration `mapstructure:"timeout"`
	AllowPrivate bool          `mapstructure:"allow_private"`
}

// MirrorConfig is how a repository's upstream is read and its cache kept. UpstreamTimeout bounds reaching the
// upstream and a request for a file that changes, DownloadTimeout the download of a file kept for good, MaxCacheSize caps the bytes cached over every repository (0 for no cap), UnusedAfter drops what nobody
// asked for that long, AllowPrivate lets an upstream be a private address.
type MirrorConfig struct {
	UpstreamTimeout time.Duration `mapstructure:"upstream_timeout"`
	DownloadTimeout time.Duration `mapstructure:"download_timeout"`
	MaxCacheSize    int64         `mapstructure:"max_cache_size"`
	UnusedAfter     time.Duration `mapstructure:"unused_after"`
	AllowPrivate    bool          `mapstructure:"allow_private"`
}

// OutboundConfig are the proxies the requests a project's settings aim may leave the server through, a mirror's
// upstream and a webhook's endpoint, each as name=url, http, https, socks5 or socks5h. A repository or a webhook
// picks one by its name, or none, which is the default.
type OutboundConfig struct {
	Proxies []string `mapstructure:"proxies" secret:"named-url"`
}

// Direct is the proxy choice of no proxy.
const Direct = "direct"

// proxyName is what a proxy is named: a word a repository or a webhook picks it by.
var proxyName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// NamedProxies reads Proxies into name to URL, an error for an entry that is not name=url of a scheme a client takes.
func (o OutboundConfig) NamedProxies() (map[string]string, error) {
	out := map[string]string{}
	for _, entry := range o.Proxies {
		name, raw, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok || !proxyName.MatchString(name) || name == Direct {
			return nil, fmt.Errorf("outbound.proxies takes name=url, a name of lowercase letters, digits, - and _, "+
				"not direct, %q is not", text.RedactNamed(entry))
		}

		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
			return nil, fmt.Errorf("outbound.proxies: %s must be http://, https://, socks5:// or socks5h:// with a host",
				name)
		}

		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("outbound.proxies names %s twice", name)
		}

		out[name] = raw
	}

	return out, nil
}

// PickProxy is a repository's or a webhook's choice of proxy as it is stored: empty for direct, a name of
// outbound.proxies, an error for one it does not name.
func (o OutboundConfig) PickProxy(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == Direct {
		return "", nil
	}

	if !slices.Contains(o.ProxyNames(), name) {
		names := append([]string{Direct}, o.ProxyNames()...)

		return "", fmt.Errorf("outbound.proxies names no proxy %s, pick one of %s", name, strings.Join(names, ", "))
	}

	return name, nil
}

// ProxyNames are the proxies' names, sorted, what a repository or a webhook may pick.
func (o OutboundConfig) ProxyNames() []string {
	named, _ := o.NamedProxies()
	names := slices.Sorted(maps.Keys(named))
	if names == nil {
		names = []string{}
	}

	return names
}

// MetricsConfig serves /metrics, in the Prometheus text format, to a scraper holding Token. Empty serves nothing.
type MetricsConfig struct {
	Token string `mapstructure:"token" secret:"hide"`
}

// RetentionConfig bounds the tables that grow on their own. Zero keeps everything.
type RetentionConfig struct {
	Sessions time.Duration `mapstructure:"sessions"`
	Audit    time.Duration `mapstructure:"audit"`

	// WebhookDeliveries is how long a finished delivery stays listed.
	WebhookDeliveries time.Duration `mapstructure:"webhook_deliveries"`

	// BlobCollect is how often the blobs nothing names are deleted, BlobGrace how old such a blob is first: an
	// upload stores its blob before its row.
	BlobCollect time.Duration `mapstructure:"blob_collect"`
	BlobGrace   time.Duration `mapstructure:"blob_grace"`
}

// DatabaseConfig is the Postgres connection.
type DatabaseConfig struct {
	DSN          string        `mapstructure:"dsn" secret:"url"`
	MaxOpenConns int           `mapstructure:"max_open_conns"`
	MaxIdleConns int           `mapstructure:"max_idle_conns"`
	MaxLifetime  time.Duration `mapstructure:"max_lifetime"`

	// ReplicaDSNs are streaming replicas for lists and reports, see database.Replicas.
	ReplicaDSNs          []string      `mapstructure:"replica_dsns" secret:"url"`
	ReplicaMaxLag        time.Duration `mapstructure:"replica_max_lag"`
	ReplicaCheckInterval time.Duration `mapstructure:"replica_check_interval"`
}

// StorageConfig is where blobs go.
type StorageConfig struct {
	// Backend is "fs" (one server, or a shared volume) or "s3" (any number of servers).
	Backend string   `mapstructure:"backend"`
	FSPath  string   `mapstructure:"fs_path"`
	S3      S3Config `mapstructure:"s3"`
}

// S3Config is the s3 backend. Keys are optional: without them the environment and then the instance role are used.
// Endpoint is for S3 compatible stores (MinIO, SeaweedFS, R2).
type S3Config struct {
	Bucket          string `mapstructure:"bucket"`
	Prefix          string `mapstructure:"prefix"`
	Region          string `mapstructure:"region"`
	Endpoint        string `mapstructure:"endpoint"`
	PathStyle       bool   `mapstructure:"path_style"`
	AccessKeyID     string `mapstructure:"access_key_id" secret:"hide"`
	SecretAccessKey string `mapstructure:"secret_access_key" secret:"hide"`
	SessionToken    string `mapstructure:"session_token" secret:"hide"`

	// Redirect sends a client reading a package to a presigned URL of the bucket instead of streaming it through
	// the server, which the client must reach then. RedirectTTL is how long such a URL works.
	Redirect    bool          `mapstructure:"redirect"`
	RedirectTTL time.Duration `mapstructure:"redirect_ttl"`
}

// CryptoConfig is the at-rest key for signing keys and second factors.
type CryptoConfig struct {
	EncryptionKey string `mapstructure:"encryption_key" secret:"hide"`
}

// LoggingConfig is one sink.
type LoggingConfig struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
	Output string `mapstructure:"output"`
	Color  bool   `mapstructure:"color"`
}

// Load reads the config file (path, or ./pkgyard.yaml) and the environment, then applies defaults.
func Load(path string) (*Config, error) {
	v := viper.New()
	if path != "" {
		v.SetConfigFile(path)
	} else {
		v.SetConfigFile("pkgyard.yaml")
	}

	v.SetEnvPrefix("PKGYARD")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// AutomaticEnv only resolves keys viper already knows about, so a value supplied only through the environment
	// needs an explicit BindEnv per key.
	walkConfig(reflect.ValueOf(Config{}), "", func(key string, _ reflect.StructField, _ reflect.Value) {
		_ = v.BindEnv(key)
	})

	for k, val := range Defaults() {
		v.SetDefault(k, val)
	}

	source := "defaults and environment"
	if err := v.ReadInConfig(); err != nil {
		if _, ok := errors.AsType[viper.ConfigFileNotFoundError](err); !ok && !os.IsNotExist(err) && !isMissingFile(err) {
			return nil, fmt.Errorf("read config: %w", err)
		}

		if path != "" {
			return nil, fmt.Errorf("read config %s: %w", path, err)
		}
	} else {
		source = v.ConfigFileUsed()
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.Source = source

	// Colour is for a person reading text on a terminal, JSON goes to a collector.
	if !v.IsSet("logging.color") {
		cfg.Logging.Color = cfg.Logging.Format == "text"
	}

	return &cfg, nil
}

// Defaults are the values a key takes when neither the file nor the environment sets it.
func Defaults() map[string]any {
	return map[string]any{
		"server.addr":                         ":3000",
		"server.read_timeout":                 30 * time.Minute,
		"server.tls.mode":                     tlsutils.ModeNone,
		"server.tls.acme.cache_dir":           "data/acme",
		"server.tls.acme.http_addr":           ":80",
		"database.max_open_conns":             25,
		"database.max_idle_conns":             25,
		"database.replica_max_lag":            10 * time.Second,
		"database.replica_check_interval":     5 * time.Second,
		"storage.backend":                     "fs",
		"storage.fs_path":                     "data/blobs",
		"storage.s3.redirect_ttl":             15 * time.Minute,
		"auth.console_session_ttl":            24 * time.Hour,
		"auth.cli_session_ttl":                24 * time.Hour,
		"auth.service_token_max_days":         DefaultServiceTokenMaxDays,
		"auth.oidc.name":                      "single sign-on",
		"auth.oidc.require_email_verified":    true,
		"auth.oidc.groups_claim":              "groups",
		"auth.oidc.default_role":              "member",
		"signing.algorithm":                   "rsa4096",
		"publish.debounce":                    2 * time.Second,
		"retention.sessions":                  7 * 24 * time.Hour,
		"retention.audit":                     90 * 24 * time.Hour,
		"retention.webhook_deliveries":        30 * 24 * time.Hour,
		"retention.blob_collect":              time.Hour,
		"retention.blob_grace":                time.Hour,
		"webhooks.timeout":                    10 * time.Second,
		"mirror.upstream_timeout":             30 * time.Second,
		"mirror.download_timeout":             30 * time.Minute,
		"mirror.unused_after":                 90 * 24 * time.Hour,
		"ratelimit.login_per_minute":          10,
		"ratelimit.actions_per_minute":        60,
		"ratelimit.token_failures_per_minute": 30,
		"limits.json_body":                    DefaultJSONBody,
		"limits.upload":                       DefaultUpload,
		"logging.level":                       "info",
		"logging.format":                      "json",
		"logging.output":                      "stdout",
	}
}
