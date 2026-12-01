package tests

import (
	"net/http"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// Two roles of a project never differ by case alone, made or renamed.
func TestRoleNameCase(t *testing.T) {
	_, st := dbtest.Open(t)

	a := projectClient{t: t, srv: server.New(testRuntime(st))}

	p := newProject(t, st, "role")
	tok, pa := member(t, st, a, p, permission.All), p.ID

	role := func(name string) map[string]any {
		return map[string]any{"name": name, "permissions": []string{"repos:read"}}
	}

	code, out := a.call("POST", "/api/v1/project/roles", tok, pa, role("Readers"))
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, out := a.call("POST", "/api/v1/project/roles", tok, pa, role("readers")); code != http.StatusConflict {
		t.Fatalf("a name differing by case: %d %v", code, out)
	}

	code, out = a.call("POST", "/api/v1/project/roles", tok, pa, role("watchers"))
	if code != http.StatusCreated {
		t.Fatalf("create another: %d %v", code, out)
	}

	id := out["role"].(map[string]any)["id"].(string)
	if code, out := a.call("PATCH", "/api/v1/project/roles/"+id, tok, pa, map[string]any{"name": "READERS"}); code != http.StatusConflict {
		t.Fatalf("a rename onto another role's name: %d %v", code, out)
	}

	if code, out := a.call("PATCH", "/api/v1/project/roles/"+id, tok, pa, map[string]any{"name": "Watchers"}); code != http.StatusOK {
		t.Fatalf("a role renamed by case alone: %d %v", code, out)
	}
}
