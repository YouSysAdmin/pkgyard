package cli

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// saRequest is one request the fake server saw.
type saRequest struct {
	method, path string
	body         map[string]any
}

// saServer answers the service account routes of project web from canned bodies and records every request.
func saServer(t *testing.T) *[]saRequest {
	t.Helper()

	var seen []saRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := saRequest{method: r.Method, path: r.URL.Path}
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &req.body)
		}

		seen = append(seen, req)
		w.Header().Set("Content-Type", "application/json")
		account := `{"id":"a1","project_id":"p1","name":"ci","description":"pushes","role_id":"r1","role":"deployers",` +
			`"created_by":"admin@example.com","created_at":"2026-11-01T00:00:00Z","tokens":[{"id":"t1","name":"gha",` +
			`"created_by":"admin@example.com","created_at":"2026-11-01T00:00:00Z","expires_at":"2027-01-01T00:00:00Z"}]}`

		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/projects/web/service-accounts":
			_, _ = w.Write([]byte(`{"service_accounts":[` + account + `]}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/projects/web/service-accounts":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"service_account":` + account + `}`))
		case r.Method == "PATCH" && r.URL.Path == "/api/v1/projects/web/service-accounts/ci":
			_, _ = w.Write([]byte(`{"service_account":` + account + `}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/projects/web/service-accounts/ci/tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":{"id":"t2","name":"gitlab","created_by":"admin@example.com",` +
				`"created_at":"2026-11-10T00:00:00Z","expires_at":"2027-02-08T00:00:00Z"},"secret":"pkgyard_sa_s3cret"}`))
		case r.Method == "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	t.Cleanup(srv.Close)

	t.Setenv("PKGYARD_SERVER", srv.URL)
	t.Setenv("PKGYARD_TOKEN", "t")
	t.Setenv("PKGYARD_PROJECT", "")

	return &seen
}

func runProject(t *testing.T, args ...string) string {
	t.Helper()

	cmd := newProjectCmd()
	var b strings.Builder
	cmd.SetOut(&b)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}

	return b.String()
}

func TestServiceAccountCommands(t *testing.T) {
	seen := saServer(t)

	out := runProject(t, "sa", "list", "--project", "web")
	for _, want := range []string{"ci", "deployers", "gha", "pushes"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list %q lacks %q", out, want)
		}
	}

	runProject(t, "service-account", "create", "ci", "--role", "deployers", "--description", "pushes", "--project", "web")
	runProject(t, "sa", "set", "ci", "--role", "readers", "--project", "web")
	runProject(t, "sa", "delete", "ci", "--project", "web")

	out = runProject(t, "sa", "token", "create", "ci", "--name", "gitlab", "--days", "30", "--project", "web")
	if !strings.Contains(out, "pkgyard_sa_s3cret") || !strings.Contains(out, "PKGYARD_TOKEN") {
		t.Fatalf("token create printed %q", out)
	}

	runProject(t, "sa", "token", "revoke", "ci", "gha", "--project", "web")

	want := []saRequest{
		{method: "GET", path: "/api/v1/projects/web/service-accounts"},
		{method: "POST", path: "/api/v1/projects/web/service-accounts",
			body: map[string]any{"name": "ci", "role": "deployers", "description": "pushes"}},
		{method: "PATCH", path: "/api/v1/projects/web/service-accounts/ci", body: map[string]any{"role": "readers"}},
		{method: "DELETE", path: "/api/v1/projects/web/service-accounts/ci"},
		{method: "POST", path: "/api/v1/projects/web/service-accounts/ci/tokens",
			body: map[string]any{"name": "gitlab", "expires_in_days": float64(30)}},
		{method: "GET", path: "/api/v1/projects/web/service-accounts"},
		{method: "DELETE", path: "/api/v1/projects/web/service-accounts/ci/tokens/t1"},
	}
	if len(*seen) != len(want) {
		t.Fatalf("requests %+v, want %+v", *seen, want)
	}

	for i, w := range want {
		got := (*seen)[i]
		if got.method != w.method || got.path != w.path {
			t.Fatalf("request %d is %s %s, want %s %s", i, got.method, got.path, w.method, w.path)
		}

		if w.body == nil {
			continue
		}

		gb, _ := json.Marshal(got.body, json.Deterministic(true))
		wb, _ := json.Marshal(w.body, json.Deterministic(true))
		if string(gb) != string(wb) {
			t.Fatalf("request %d body %s, want %s", i, gb, wb)
		}
	}
}

// Without --days the server's default applies, so nothing is sent for it.
func TestServiceTokenDaysDefault(t *testing.T) {
	seen := saServer(t)

	runProject(t, "sa", "token", "create", "ci", "--name", "gitlab", "--project", "web")
	if _, sent := (*seen)[0].body["expires_in_days"]; sent {
		t.Fatalf("expires_in_days sent without --days: %v", (*seen)[0].body)
	}
}

func TestServiceAccountNeedsProject(t *testing.T) {
	saServer(t)

	cmd := newProjectCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"sa", "list"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "no project") {
		t.Fatalf("got %v, want a no project refusal", err)
	}
}
