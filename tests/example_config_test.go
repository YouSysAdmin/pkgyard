package tests

import (
	"os"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// examples/pkgyard.yaml names every setting with its environment variable, and loads as a valid file once the
// required secrets are given.
func TestExampleConfigNamesEverySetting(t *testing.T) {
	data, err := os.ReadFile("../examples/pkgyard.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range env.Settings(&env.Config{}) {
		if !strings.Contains(string(data), "# "+s.Env+"\n") {
			t.Errorf("examples/pkgyard.yaml lacks %s (%s)", s.Name, s.Env)
		}
	}

	t.Setenv("PKGYARD_DATABASE_DSN", "postgres://x")
	t.Setenv("PKGYARD_AUTH_JWT_SECRET", strings.Repeat("s", 32))
	t.Setenv("PKGYARD_CRYPTO_ENCRYPTION_KEY", strings.Repeat("k", 32))
	cfg, err := env.Load("../examples/pkgyard.yaml")
	if err != nil {
		t.Fatal(err)
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("the example does not validate: %v", err)
	}
}
