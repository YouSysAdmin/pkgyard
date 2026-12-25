package tests

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A token can be no wider than whoever mints it: tokens:write alone mints nothing, and a reader mints a read token.
func TestTokenNoWiderThanMinter(t *testing.T) {
	_, st := dbtest.Open(t)
	srv := server.New(testRuntime(st))
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "tokwide")
	issuer := member(t, st, a, p, "tokens:write")
	reader := member(t, st, a, p, "tokens:write", "repos:read", "packages:read")

	for _, level := range []string{"read", "write", "delete"} {
		if code, _ := a.call("POST", "/api/v1/tokens", issuer, p.ID, map[string]any{"name": "i-" + level, "permission": level}); code != http.StatusForbidden {
			t.Errorf("tokens:write alone minted a %s token: %d", level, code)
		}
	}

	if code, out := a.call("POST", "/api/v1/tokens", reader, p.ID, map[string]any{"name": "r", "permission": "read"}); code != http.StatusCreated {
		t.Errorf("a reader minting a read token: %d %v", code, out)
	}

	if code, _ := a.call("POST", "/api/v1/tokens", reader, p.ID, map[string]any{"name": "w", "permission": "write"}); code != http.StatusForbidden {
		t.Errorf("a reader minted a write token: %d", code)
	}
}

// Every header form of a session reaches a repository on the same terms: one that owes a second factor reaches none.
func TestRepoSessionOwesSecondFactorByAnyHeader(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "owes")
	owner := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "priv"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	key := "/r/" + p.Name + "/priv/key.asc"
	if code, _ := send(t, srv, "GET", key, nil, map[string]string{"Authorization": basic(owner)}); code != http.StatusOK {
		t.Fatalf("the owner's session as a Basic password: %d", code)
	}

	rt.Config.Auth.RequireSecondFactor = true
	owes := member(t, st, a, p, "repos:read", "packages:read")
	for name, header := range map[string]string{"bearer": "Bearer " + owes, "basic": basic(owes), "bare": owes} {
		if code, _ := send(t, srv, "GET", key, nil, map[string]string{"Authorization": header}); code != http.StatusUnauthorized {
			t.Errorf("a session owing a second factor, sent as %s: %d", name, code)
		}
	}
}

// A write to a repository from another site's page is refused whatever credential the browser attaches.
func TestRepoWriteCrossSiteByBasic(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "xsite")
	owner := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "py", "type": "pypi"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("POST", "/api/v1/tokens", owner, p.ID, map[string]any{"name": "ci", "permission": "write"})
	token, _ := out["secret"].(string)
	legacy := "/r/" + p.Name + "/py/legacy/"
	cross := map[string]string{"Authorization": basic(token), "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site",
		"Content-Type": "multipart/form-data; boundary=x"}
	if code, _ := send(t, srv, "POST", legacy, strings.NewReader("--x--\r\n"), cross); code != http.StatusUnauthorized {
		t.Errorf("a cross-site write with a Basic credential: %d", code)
	}

	// A package tool sends neither header and gets past the origin check to the upload itself.
	tool := map[string]string{"Authorization": basic(token), "Content-Type": "multipart/form-data; boundary=x"}
	if code, _ := send(t, srv, "POST", legacy, strings.NewReader("--x--\r\n"), tool); code == http.StatusUnauthorized {
		t.Errorf("a tool's write was refused as cross-site")
	}
}

// An OS mirror's upstream holds no shell syntax, the steps machines run are built from it.
func TestOSMirrorUpstreamIsPlain(t *testing.T) {
	_, st := dbtest.Open(t)
	srv := server.New(testRuntime(st))
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "osplain")
	tok := member(t, st, a, p, "repos:read", "repos:write")

	for _, up := range []string{
		"https://deb.debian.org/debian';touch$IFS/tmp/x;'",
		"https://deb.debian.org/debian?x=' ; id ; '",
		"https://deb.debian.org/debian#frag",
		"https://x';touch$IFS'zz';'(a)+b*c&d/debian",
		"https://deb.debian.org$x/debian",
	} {
		if code, _ := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "deb", "upstream": up, "upstream_format": "apt"}); code != http.StatusBadRequest {
			t.Errorf("upstream %q: %d", up, code)
		}
	}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "deb", "upstream": "https://deb.debian.org/debian", "upstream_format": "apt"}); code != http.StatusCreated {
		t.Fatalf("a plain upstream: %d %v", code, out)
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/deb", tok, p.ID, map[string]any{"upstream": "https://deb.debian.org/debian?r='x'"}); code != http.StatusBadRequest {
		t.Errorf("a PATCH to an upstream with a query: %d", code)
	}
}

// Kept upstream credentials follow the origin: moving the upstream to plain http on the same host drops them.
func TestUpstreamCredentialsDroppedOnSchemeChange(t *testing.T) {
	_, st := dbtest.Open(t)
	srv := server.New(testRuntime(st))
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "credscheme")
	owner := member(t, st, a, p, permission.All)
	writer := member(t, st, a, p, "repos:read", "repos:write")
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "hub", "type": "oci",
		"upstream": "https://registry.example", "upstream_username": "u", "upstream_password": "secret"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	hasPassword := func() any {
		_, out := a.call("GET", "/api/v1/repos/hub", owner, p.ID, nil)
		up, _ := out["upstream"].(map[string]any)

		return up["has_password"]
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/hub", writer, p.ID, map[string]any{"upstream": "https://registry.example:443/"}); code != http.StatusOK || hasPassword() != true {
		t.Errorf("the same origin, its port named, dropped the credentials: %d", code)
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/hub", writer, p.ID, map[string]any{"upstream": "http://registry.example"}); code != http.StatusOK || hasPassword() != false {
		t.Errorf("credentials kept on a move to plain http: %d", code)
	}
}

// A write refused for want of any credential leaves no audit row, a refused person's still does.
func TestAuditSkipsAnonymousRepoWrites(t *testing.T) {
	_, st := dbtest.Open(t)
	srv := server.New(testRuntime(st))
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "auditanon")
	owner := member(t, st, a, p, permission.All)
	ctx := context.Background()
	count := func() int {
		_, n, err := st.Audit.List(ctx, store.AuditFilter{}, 1, 0)
		must(t, err)

		return n
	}

	before := count()
	for i := range 5 {
		_, _ = send(t, srv, "DELETE", fmt.Sprintf("/r/ghost/ghost/%d", i), nil, nil)
		_, _ = send(t, srv, "PUT", fmt.Sprintf("/v2/ghost/ghost/img/manifests/t%d", i), strings.NewReader("{}"),
			map[string]string{"Authorization": "Bearer pkgyard_at_bogus"})
		// The router takes these too: another case, an empty segment, a name the registry refuses before auth.
		_, _ = send(t, srv, "DELETE", fmt.Sprintf("/R/ghost/ghost/%d", i), nil, nil)
		_, _ = send(t, srv, "PUT", fmt.Sprintf("/V2/ghost/ghost/img/manifests/t%d", i), strings.NewReader("{}"), nil)
		_, _ = send(t, srv, "DELETE", fmt.Sprintf("/r/ghost/ghost/a//b%d", i), nil, nil)
		_, _ = send(t, srv, "PUT", fmt.Sprintf("/v2/Ghost/ghost/img/manifests/t%d", i), strings.NewReader("{}"), nil)
	}

	if n := count(); n != before {
		t.Errorf("anonymous refused writes were audited: %d rows", n-before)
	}

	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "py", "type": "pypi"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	// npm ping answers reads alone, a write method on it is no ping and adds no row.
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "js", "type": "npm"}); code != http.StatusCreated {
		t.Fatalf("create npm: %d %v", code, out)
	}

	before = count()
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if code, _ := send(t, srv, m, "/r/"+p.Name+"/js/-/ping", nil, nil); code == http.StatusOK {
			t.Errorf("an anonymous %s of npm ping answered 200", m)
		}
	}

	if n := count(); n != before {
		t.Errorf("anonymous writes to npm ping were audited: %d rows", n-before)
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/js/-/ping", nil,
		map[string]string{"Authorization": "Bearer " + owner}); code != http.StatusOK {
		t.Errorf("npm ping: %d", code)
	}

	before = count()
	_, _ = send(t, srv, "POST", "/r/"+p.Name+"/py/legacy/", bytes.NewReader([]byte("--x--\r\n")),
		map[string]string{"Authorization": "Bearer " + owner, "Content-Type": "multipart/form-data; boundary=x"})
	if n := count(); n == before {
		t.Errorf("a signed-in write was not audited")
	}
}

// The refresher fetches only what lies in a target's repodata, whatever repomd.xml names.
func TestRefreshKeepsToRepodata(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "repodata")
	tok := member(t, st, a, p, permission.All)

	repomd := `<repomd><data type="primary"><location href="repodata/aa-primary.xml.gz"/></data>
<data type="x"><location href="../../../../outside/blob.bin"/></data></repomd>`
	upstream := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rocky/9/BaseOS/x86_64/os/repodata/repomd.xml" {
			_, _ = w.Write([]byte(repomd))

			return
		}

		_, _ = w.Write([]byte("data"))
	}}
	upstreamSrv := httptest.NewServer(upstream)
	defer upstreamSrv.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "rocky", "upstream": upstreamSrv.URL + "/rocky", "upstream_format": "rpm"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, _ := a.call("PUT", "/api/v1/repos/rocky/refresh", tok, p.ID, map[string]any{"targets": []string{"9/BaseOS/x86_64/os"}}); code != http.StatusOK {
		t.Fatalf("set the refresh: %d", code)
	}

	_, _ = mirror.NewRefresher(rt, mirror.New(rt)).Once(context.Background())

	_, out := a.call("GET", "/api/v1/repos/rocky/refresh", tok, p.ID, nil)
	f, _ := out["refresh"].(map[string]any)
	if !strings.Contains(fmt.Sprint(f["last_error"]), "outside its repodata") {
		t.Errorf("the refresh took a path outside repodata: %v", f)
	}

	for path, n := range upstream.asked {
		if strings.Contains(path, "outside") && n > 0 {
			t.Errorf("the upstream was asked for %s", path)
		}
	}
}

// A write method tells a private repository apart from a missing one to no stranger: every type answers 401 as a
// missing repository does.
func TestPrivateRepoWriteAnswersAsMissing(t *testing.T) {
	_, st := dbtest.Open(t)
	srv := server.New(testRuntime(st))
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "privwrite")
	owner := member(t, st, a, p, permission.All)
	for _, typ := range []string{"system", "npm", "pypi", "gem"} {
		if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "p-" + typ, "type": typ,
			"visibility": "private"}); code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", typ, code, out)
		}
	}

	paths := []string{"p-system/x", "p-npm/-/ping", "p-npm/left-pad", "p-pypi/legacy/", "p-gem/api/v1/gems", "missing/x"}
	for _, path := range paths {
		for _, m := range []string{"POST", "PUT", "DELETE"} {
			for _, auth := range []map[string]string{nil, {"Authorization": "Bearer pkgyard_at_bogus"}} {
				if code, _ := send(t, srv, m, "/r/"+p.Name+"/"+path, nil, auth); code != http.StatusUnauthorized {
					t.Errorf("%s %s (%v): %d, a missing repository answers 401", m, path, auth != nil, code)
				}
			}
		}
	}
}

// A 502 says the upstream failed, never its address: one may carry a token in its path or query.
func TestUpstreamFailureHidesAddress(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "echo")
	owner := member(t, st, a, p, permission.All)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()

	for _, r := range []map[string]any{
		{"name": "gq", "type": "gem", "upstream": upstream.URL + "/gems?token=QUERYSECRET"},
		{"name": "np", "type": "npm", "upstream": upstream.URL + "/PATHSECRET/npm/"},
		{"name": "py", "type": "pypi", "upstream": upstream.URL + "/PYSECRET/simple"},
	} {
		r["visibility"] = "public"
		if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, r); code != http.StatusCreated {
			t.Fatalf("create %v: %d %v", r["name"], code, out)
		}
	}

	for _, path := range []string{"gq/info/rails", "np/express", "py/simple/six/"} {
		code, body := send(t, srv, "GET", "/r/"+p.Name+"/"+path, nil, nil)
		if code != http.StatusBadGateway || strings.Contains(string(body), "SECRET") ||
			strings.Contains(string(body), upstream.URL) {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
}

// A NUL in a body, which Postgres text refuses, does not keep the action it came with out of the audit trail.
func TestAuditKeepsRequestWithNUL(t *testing.T) {
	db, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "nul")
	tok := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gone"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	if code, out := a.call("DELETE", "/api/v1/repos/gone", tok, p.ID, map[string]any{"x": "a\x00b"}); code != http.StatusNoContent {
		t.Fatalf("delete: %d %v", code, out)
	}

	var n int
	must(t, db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE method = 'DELETE' AND outcome = 'ok'`).Scan(&n))
	if n != 1 {
		t.Errorf("the delete has %d audit entries, want 1", n)
	}
}
