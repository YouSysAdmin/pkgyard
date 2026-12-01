package text

import (
	"strings"
	"testing"
)

// A password in the userinfo or in a query parameter never reaches the redacted name.
func TestRedactDSNMasksQueryPasswords(t *testing.T) {
	for _, dsn := range []string{
		"postgres://pkgyard:hunter2@db:5432/pkgyard?sslmode=disable",
		"postgres://pkgyard@db:5432/pkgyard?password=hunter2&sslmode=require",
		"postgres://db/pkgyard?sslmode=verify-full&sslpassword=hunter2",
		"postgres://db/pkgyard?Password=hunter2",
		"postgres://db/pkgyard?pass%77ord=hunter2",
		"host=db user=pkgyard password=hunter2",
	} {
		got := RedactDSN(dsn)
		if strings.Contains(got, "hunter2") {
			t.Errorf("RedactDSN(%q) = %q", dsn, got)
		}
	}

	if got := RedactDSN("postgres://pkgyard@db:5432/pkgyard?sslmode=disable&password=x"); !strings.Contains(got, "sslmode=disable") || !strings.Contains(got, "db:5432") {
		t.Errorf("the rest of the dsn is kept: %q", got)
	}
}
