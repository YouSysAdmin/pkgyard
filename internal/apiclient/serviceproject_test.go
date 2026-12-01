package apiclient

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A service token without PKGYARD_PROJECT acts in the one project the server lists for it, a person's token does not.
func TestServiceTokenFindsItsProject(t *testing.T) {
	projects := `{"projects":[{"id":"p-1"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects" {
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(projects))
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PKGYARD_PROJECT", "")
	t.Setenv("PKGYARD_SERVER", srv.URL)

	t.Setenv("PKGYARD_TOKEN", ServiceTokenPrefix+"secret")
	c, err := FromEnvOrSaved("")
	if err != nil || c.Project != "p-1" {
		t.Fatalf("service token: project %q, err %v", c.Project, err)
	}

	t.Setenv("PKGYARD_TOKEN", "a-person-token")
	c, err = FromEnvOrSaved("")
	if err != nil || c.Project != "" {
		t.Fatalf("person token: project %q, err %v", c.Project, err)
	}

	projects = `{"projects":[{"id":"p-1"},{"id":"p-2"}]}`
	t.Setenv("PKGYARD_TOKEN", ServiceTokenPrefix+"secret")
	if _, err := FromEnvOrSaved(""); err == nil {
		t.Fatal("a service token listing two projects was taken")
	}
}
