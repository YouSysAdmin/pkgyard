package server

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// Every write the console or the CLI can make reads as a sentence in the audit trail.
// A new route without an entry in actions fails here.
func TestEveryWriteRouteIsDescribed(t *testing.T) {
	app := fiber.New()
	registerRoutes(app, &env.Runtime{Config: &env.Config{}, Log: slog.New(slog.DiscardHandler)})

	// The passkey prompt is a step of a sign-in, not an act.
	quiet := map[string]bool{"POST /app/api/auth/2fa/passkey/begin": true}
	for _, r := range app.GetRoutes(true) {
		switch r.Method {
		case fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
		default:
			continue
		}

		key := r.Method + " " + r.Path
		if quiet[key] || r.Path == "/" || r.Path == "/app/api" || r.Path == "/api/v1" {
			continue
		}

		if _, ok := actions[key]; !ok {
			t.Errorf("%s has no entry in actions (auditdescribe.go)", key)
		}
	}
}

func TestMatchActionPrefersLiterals(t *testing.T) {
	a, params, ok := matchAction("POST", "/api/v1/projects")
	if !ok || a.kind != kindNew || len(params) != 0 {
		t.Fatalf("/projects = %+v %v", a, params)
	}

	a, params, ok = matchAction("POST", "/api/v1/projects/0192/service-accounts")
	if !ok || a.kind != kindNew || params["id"] != "0192" {
		t.Fatalf("/projects/:id/service-accounts = %+v %v", a, params)
	}
}

// Fiber routes without case, so a path in another case is the same route, its parameters kept as sent.
func TestMatchActionIgnoresCase(t *testing.T) {
	a, params, ok := matchAction("POST", "/API/V1/Projects/AbC/Service-Accounts")
	if !ok || a.kind != kindNew || params["id"] != "AbC" {
		t.Fatalf("mixed case = %+v %v", a, params)
	}

	if a, _, ok := matchAction("POST", "/App/Api/Auth/2FA"); !ok || !a.bare {
		t.Fatalf("mixed case sign-in step keeps its body: %+v", a)
	}
}

func TestOutcomeAndSignIn(t *testing.T) {
	if o, msg := outcome(403, map[string]any{"error": "no"}); o != "refused" || msg != "no" {
		t.Fatal(o, msg)
	}

	if s := signInSummary("signed in", "refused", nil); s != "tried to sign in" {
		t.Fatal(s)
	}

	if s := signInSummary("signed in", "ok", map[string]any{"second_factor": map[string]any{}}); s != "entered the password, a second factor was asked" {
		t.Fatal(s)
	}
}

// The steps of a sign-in and of adding a factor keep no body.
func TestCeremoniesKeepNoBody(t *testing.T) {
	for _, path := range []string{"/app/api/auth/passkeys/finish", "/app/api/auth/2fa/passkey/finish", "/app/api/auth/2fa"} {
		if a, _, ok := matchAction("POST", path); !ok || !a.bare {
			t.Errorf("%s keeps its body", path)
		}
	}
}

// Every /api/v1 route says what it requires: a permission in the project, the administrator, or a session alone.
// A route registered around the gate would serve every member of every project.
func TestEveryRouteDeclaresAccess(t *testing.T) {
	app := fiber.New()
	registerRoutes(app, &env.Runtime{Config: &env.Config{}, Log: slog.New(slog.DiscardHandler)})

	for _, r := range app.GetRoutes(true) {
		if !strings.HasPrefix(r.Path, "/api/v1/") || r.Method == fiber.MethodHead {
			continue
		}

		if _, ok := declared[r.Method+" "+r.Path]; !ok {
			t.Errorf("%s %s declares no access, register it through gated", r.Method, r.Path)
		}
	}
}
