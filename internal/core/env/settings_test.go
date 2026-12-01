package env

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/text"
)

// A key that looks like it holds a secret is tagged secret, or named here as one that does not.
func TestSettingsHideSecrets(t *testing.T) {
	looksSecret := regexp.MustCompile(`secret|password|token|dsn|_key|webhook`)
	notSecret := []string{"auth.service_token_max_days", "ratelimit.token_failures_per_minute",
		"retention.webhook_deliveries", "webhooks.timeout", "webhooks.allow_private",
		"mirror.upstream_timeout", "mirror.max_cache_size", "mirror.unused_after", "mirror.allow_private"}
	c := &Config{}
	c.Auth.JWTSecret, c.Crypto.EncryptionKey, c.Auth.BootstrapPassword = "jwt-value", "enc-value", "pw-value"
	c.Database.DSN = "postgres://pkgyard:hunter2@db:5432/pkgyard?sslmode=disable"
	c.Database.ReplicaDSNs = []string{"host=replica user=pkgyard password=hunter3 dbname=pkgyard"}
	c.Metrics.Token = "secret-path"

	for _, s := range Settings(c) {
		if looksSecret.MatchString(s.Name) && !s.Hidden && !strings.Contains(s.Name, "dsn") && !slices.Contains(notSecret, s.Name) {
			t.Errorf("%s looks like a secret and is shown, tag it secret:\"hide\" or name it in notSecret", s.Name)
		}

		for _, leaked := range []string{"jwt-value", "enc-value", "pw-value", "hunter2", "hunter3", "secret-path"} {
			if strings.Contains(s.Value, leaked) {
				t.Errorf("%s shows %q", s.Name, s.Value)
			}
		}
	}

	byName := map[string]Setting{}
	for _, s := range Settings(c) {
		byName[s.Name] = s
	}

	if s := byName["database.dsn"]; !strings.Contains(s.Value, "db:5432") || !s.Set {
		t.Errorf("the dsn is shown without its password: %+v", s)
	}

	if s := byName["auth.jwt_secret"]; !s.Hidden || !s.Set || s.Value != "" {
		t.Errorf("a set secret: %+v", s)
	}
}

// A password in the userinfo or in a query parameter is masked, a key=value string is hidden whole.
func TestRedactURLMasksPasswords(t *testing.T) {
	for _, s := range []string{
		"postgres://pkgyard:hunter2@db:5432/pkgyard?sslmode=disable",
		"postgres://pkgyard@db/pkgyard?password=hunter2&sslmode=require",
		"postgres://db/pkgyard?sslmode=verify-full&sslpassword=hunter2",
		"postgres://db/pkgyard?pass%77ord=hunter2",
		"host=db user=pkgyard password=hunter2",
		"host=db user=pkgyard sslpassword=hunter2",
		"host=db user=pkgyard password = hunter2",
		"host=db user=pkgyard password= hunter2",
		"host=db user=pkgyard password ='hunter2 x'",
		`host=db password='a b\' hunter2' user=pkgyard`,
		"password=x:hunter2 host=db",
	} {
		got := text.RedactDSN(s)
		if strings.Contains(got, "hunter2") {
			t.Errorf("text.RedactDSN(%q) = %q", s, got)
		}
	}

	if got := text.RedactDSN("postgres://pkgyard@db/pkgyard?password=x&sslmode=disable"); !strings.Contains(got, "sslmode=disable") {
		t.Errorf("the rest of the url is kept: %q", got)
	}

	if got := text.RedactDSN("host=db user=pkgyard password = hunter2"); got != "(redacted dsn)" {
		t.Errorf("a key=value string is shown: %q", got)
	}

	if got := text.RedactDSN(""); got != "" {
		t.Errorf("an empty dsn shows %q", got)
	}
}

func TestSettingsDurations(t *testing.T) {
	c := &Config{}
	c.Retention.Sessions, c.Retention.Audit = 30*time.Minute, 90*time.Second
	for _, s := range Settings(c) {
		want := map[string]string{"retention.sessions": "30m", "retention.audit": "1m30s"}[s.Name]
		if want != "" && s.Value != want {
			t.Errorf("%s shows %q, not %q", s.Name, s.Value, want)
		}
	}
}
