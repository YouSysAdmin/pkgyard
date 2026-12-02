package tests

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// Packages promote from one dist to another, the files shared. A snapshot freezes a dist as a new one: what came
// after is not in it, nothing writes to it, and promoting it back with replace rolls the dist back.
func TestPromoteAndSnapshots(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	pub := publish.New(rt)
	p := newProject(t, st, "snap")
	tok := member(t, st, a, p, permission.All)
	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "stable", "visibility": "public",
		"sign_packages": "off"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	upload := func(dist, file string) int {
		t.Helper()
		code, _ := send(t, srv, "POST", "/api/v1/repos/stable/packages?dist="+dist, bytes.NewReader(fixture(t, file)), auth)

		return code
	}

	packages := func(dist string) string {
		t.Helper()
		_, _ = pub.Once(t.Context())
		_, body := send(t, srv, "GET", "/r/"+p.Name+"/stable/apt/dists/"+dist+"/main/binary-amd64/Packages", nil, nil)

		return string(body)
	}

	if upload("testing", "hello.deb") != http.StatusCreated {
		t.Fatal("upload to testing")
	}

	code, out := a.call("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt", "from": "testing", "to": "bookworm"})
	if code != http.StatusOK || out["copied"] != float64(1) {
		t.Fatalf("promote: %d %v", code, out)
	}

	if !strings.Contains(packages("bookworm"), "Version: 1:1.2.3~rc1-2") {
		t.Fatalf("bookworm after the promote")
	}

	if _, out := a.call("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt", "from": "testing", "to": "bookworm"}); out["skipped"] != float64(1) {
		t.Errorf("promoted again: %v", out)
	}

	// A snapshot of bookworm, then a newer version in bookworm alone.
	code, out = a.call("POST", "/api/v1/repos/stable/snapshots", tok, p.ID, map[string]any{"format": "apt", "dist": "bookworm", "name": "bookworm-2026.11"})
	if code != http.StatusCreated {
		t.Fatalf("snapshot: %d %v", code, out)
	}

	if upload("bookworm", "hello-new.deb") != http.StatusCreated {
		t.Fatal("a newer version")
	}

	if snap, live := packages("bookworm-2026.11"), packages("bookworm"); strings.Contains(snap, "1.2.4") || !strings.Contains(snap, "1.2.3") ||
		!strings.Contains(live, "1.2.4") {
		t.Errorf("snapshot:\n%s\nbookworm:\n%s", snap, live)
	}

	// Frozen: no upload, no delete, no promote into it.
	if code := upload("bookworm-2026.11", "hello-new.deb"); code != http.StatusConflict {
		t.Errorf("an upload to the snapshot: %d", code)
	}

	_, list := a.call("GET", "/api/v1/repos/stable/packages?dist=bookworm-2026.11", tok, p.ID, nil)
	id := list["packages"].([]any)[0].(map[string]any)["id"].(string)
	if code, _ := a.raw("DELETE", "/api/v1/repos/stable/packages/"+id, tok, p.ID, nil); code != http.StatusConflict {
		t.Errorf("a delete in the snapshot: %d", code)
	}

	if code, _ := a.raw("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt", "from": "testing", "to": "bookworm-2026.11"}); code != http.StatusConflict {
		t.Errorf("a promote into the snapshot: %d", code)
	}

	// Another spelling of the snapshot is the snapshot, or no dist.
	for _, to := range []string{"bookworm-2026.11 ", " bookworm-2026.11", "bookworm-2026.11\t"} {
		if code, _ := a.raw("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt",
			"from": "testing", "to": to}); code != http.StatusConflict {
			t.Errorf("a promote into the snapshot as %q: %d", to, code)
		}
	}

	if code, _ := a.raw("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt",
		"from": "testing", "to": "bookworm 2026"}); code != http.StatusBadRequest {
		t.Errorf("a promote into a dist that is no word: %d", code)
	}

	// Rolled back: bookworm holds what the snapshot does, the newer version removed.
	code, out = a.call("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "apt", "from": "bookworm-2026.11",
		"to": "bookworm", "replace": true})
	if code != http.StatusOK || out["removed"] != float64(1) || strings.Contains(packages("bookworm"), "1.2.4") {
		t.Errorf("rollback: %d %v", code, out)
	}

	// rpm puts the dist in the path, the copy gets its own, the same file.
	if upload("testing", "hello.rpm") != http.StatusCreated {
		t.Fatal("rpm upload")
	}

	if code, out := a.call("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "rpm", "from": "testing", "to": "el9",
		"packages": []string{"hello-pkgyard@1:1.2.3~rc1-2"}}); code != http.StatusOK || out["copied"] != float64(1) {
		t.Fatalf("rpm promote: %d %v", code, out)
	}

	_, _ = pub.Once(t.Context())
	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/stable/rpm/el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm", nil, nil); code != http.StatusOK {
		t.Errorf("the promoted rpm: %d", code)
	}

	// pacman has no dists, an npm repository no promotes.
	if code, _ := a.raw("POST", "/api/v1/repos/stable/promote", tok, p.ID, map[string]any{"format": "arch", "from": "a", "to": "b"}); code != http.StatusBadRequest {
		t.Errorf("pacman: %d", code)
	}

	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "js", "type": "npm"})
	if code, _ := a.raw("POST", "/api/v1/repos/js/snapshots", tok, p.ID, map[string]any{"format": "apt", "dist": "a", "name": "b"}); code != http.StatusBadRequest {
		t.Errorf("an npm repository: %d", code)
	}

	// Listed, then deleted with its packages and index.
	_, out = a.call("GET", "/api/v1/repos/stable/snapshots", tok, p.ID, nil)
	snaps := out["snapshots"].([]any)
	if len(snaps) != 1 || snaps[0].(map[string]any)["source"] != "bookworm" || snaps[0].(map[string]any)["packages"] != float64(1) {
		t.Errorf("snapshots: %v", out)
	}

	if code, _ := a.raw("DELETE", "/api/v1/repos/stable/snapshots/apt/bookworm-2026.11", tok, p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}

	_, _ = pub.Once(t.Context())
	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/stable/apt/dists/bookworm-2026.11/InRelease", nil, nil); code != http.StatusNotFound {
		t.Errorf("the deleted snapshot's index: %d", code)
	}
}
