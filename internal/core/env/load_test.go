package env

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReplicasFromEnv(t *testing.T) {
	t.Setenv("PKGYARD_DATABASE_REPLICA_DSNS", "postgres://a/pkgyard,postgres://b/pkgyard")
	t.Setenv("PKGYARD_DATABASE_REPLICA_MAX_LAG", "3s")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(cfg.Database.ReplicaDSNs, []string{"postgres://a/pkgyard", "postgres://b/pkgyard"}) {
		t.Errorf("replica_dsns = %q", cfg.Database.ReplicaDSNs)
	}

	if cfg.Database.ReplicaMaxLag != 3*time.Second || cfg.Database.ReplicaCheckInterval != 5*time.Second {
		t.Errorf("lag %v, interval %v", cfg.Database.ReplicaMaxLag, cfg.Database.ReplicaCheckInterval)
	}
}

func TestTLSFromEnv(t *testing.T) {
	t.Setenv("PKGYARD_SERVER_TLS_MODE", "acme")
	t.Setenv("PKGYARD_SERVER_TLS_ACME_EMAIL", "ops@example.com")
	t.Setenv("PKGYARD_SERVER_PUBLIC_URL", "https://pkgyard.example.com")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Server.TLS.Mode != "acme" || cfg.Server.TLS.ACME.Email != "ops@example.com" || cfg.Server.TLS.ACME.HTTPAddr != ":80" {
		t.Errorf("tls = %+v", cfg.Server.TLS)
	}

	if !slices.Equal(cfg.TLSHosts(), []string{"pkgyard.example.com"}) {
		t.Errorf("hosts = %q", cfg.TLSHosts())
	}
}

func TestTLSValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		tls  TLSConfig
		url  string
		bad  bool
	}{
		{"none", TLSConfig{Mode: "none"}, "http://localhost:3000", false},
		{"manual without files", TLSConfig{Mode: "manual"}, "https://pkgyard.example.com", true},
		{"manual", TLSConfig{Mode: "manual", Cert: "c", Key: "k"}, "https://pkgyard.example.com", false},
		{"self over http", TLSConfig{Mode: "self"}, "http://pkgyard.example.com", true},
		{"acme without a host", TLSConfig{Mode: "acme"}, "", true},
		{"acme with hosts", TLSConfig{Mode: "acme", Hosts: []string{"pkgyard.example.com"}}, "https://pkgyard.example.com", false},
		{"typo", TLSConfig{Mode: "letsencrypt"}, "https://pkgyard.example.com", true},
	} {
		cfg := &Config{Server: ServerConfig{PublicURL: c.url, TLS: c.tls}}
		if bad := len(cfg.validateTLS()) > 0; bad != c.bad {
			t.Errorf("%s: refused %v, want %v (%v)", c.name, bad, c.bad, cfg.validateTLS())
		}
	}
}

// Colour is on for text on a terminal and off for json, unless logging.color says otherwise.
func TestLoggingColorFollowsFormat(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Logging.Color {
		t.Error("colour on for json")
	}

	t.Setenv("PKGYARD_LOGGING_FORMAT", "text")
	if cfg, err = Load(""); err != nil {
		t.Fatal(err)
	}

	if !cfg.Logging.Color {
		t.Error("colour off for text")
	}

	t.Setenv("PKGYARD_LOGGING_COLOR", "false")
	if cfg, err = Load(""); err != nil {
		t.Fatal(err)
	}

	if cfg.Logging.Color {
		t.Error("logging.color false was not honoured")
	}
}

func TestRetentionDefaultsAndChecks(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}

	day := 24 * time.Hour
	if r := cfg.Retention; r.Sessions != 7*day || r.Audit != 90*day {
		t.Errorf("retention = %+v", r)
	}

	cfg.Database.DSN, cfg.Auth.JWTSecret, cfg.Crypto.EncryptionKey = "postgres://x", strings.Repeat("s", 32), strings.Repeat("k", 32)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("defaults refused: %v", err)
	}

	cfg.Retention.Audit = -time.Hour
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "retention.audit") {
		t.Errorf("a negative audit window was accepted: %v", err)
	}
}
