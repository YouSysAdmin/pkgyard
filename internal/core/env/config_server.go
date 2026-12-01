package env

import (
	"net/url"
	"time"
)

// ServerConfig is the HTTP listener: console and REST API.
type ServerConfig struct {
	Addr string `mapstructure:"addr"`

	// PublicURL is how browsers reach the console, used for cookie security and absolute links.
	// Empty is fine for a dev instance.
	PublicURL string `mapstructure:"public_url"`

	// TrustedProxies are the load balancers in front, addresses or CIDR ranges.
	// A request from one is taken to come from the first address of its X-Forwarded-For, for rate limits,
	// sessions and the audit trail. Empty trusts no header.
	TrustedProxies []string `mapstructure:"trusted_proxies"`

	// TLS makes the HTTP listener serve https itself, for an installation without a proxy in front.
	TLS TLSConfig `mapstructure:"tls"`

	// ReadTimeout bounds reading a whole request, its body included, so it is what the largest package takes over
	// the slowest link that uploads one.
	ReadTimeout time.Duration `mapstructure:"read_timeout"`
}

// TLSConfig is how the HTTP listener gets its certificate: none, manual (files on disk),
// self (signed by an authority made at start) or acme.
type TLSConfig struct {
	Mode string `mapstructure:"mode"`
	Cert string `mapstructure:"cert"`
	Key  string `mapstructure:"key"`

	// Hosts are the names on a self or acme certificate. Empty is the host of server.public_url.
	Hosts []string   `mapstructure:"hosts"`
	ACME  ACMEConfig `mapstructure:"acme"`
}

// ACMEConfig is the ACME account and where its state is kept.
type ACMEConfig struct {
	Email     string `mapstructure:"email"`
	CacheDir  string `mapstructure:"cache_dir"`
	HTTPAddr  string `mapstructure:"http_addr"`
	Directory string `mapstructure:"directory"`
}

// PublicHost is the host of server.public_url, empty without one.
func (c *Config) PublicHost() string {
	u, err := url.Parse(c.Server.PublicURL)
	if err != nil {
		return ""
	}

	return u.Hostname()
}

// TLSHosts are the names the https certificate is for: the configured ones, else the host of the public URL.
func (c *Config) TLSHosts() []string {
	if len(c.Server.TLS.Hosts) > 0 {
		return c.Server.TLS.Hosts
	}

	u, err := url.Parse(c.Server.PublicURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}

	return []string{u.Hostname()}
}
