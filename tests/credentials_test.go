package tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// authUpstream answers its files only to the credential it is given, and records what every path was sent.
type authUpstream struct {
	mu    sync.Mutex
	want  string
	files map[string]string
	sent  map[string]string
}

func (u *authUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()

	u.sent[r.URL.EscapedPath()] = r.Header.Get("Authorization")
	if u.want != "" && r.Header.Get("Authorization") != u.want {
		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	body, ok := u.files[r.URL.EscapedPath()]
	if !ok {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	_, _ = w.Write([]byte(body))
}

func (u *authUpstream) got(path string) string {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.sent[path]
}

// An upstream that signs in, a paid gem source or a private npm registry: its credentials given in the address as a
// Gemfile carries them, or as a user and a token, are kept sealed and never answered, logged or put in the steps a
// machine runs. The upstream is sent them, a file listed on another host never is.
func TestUpstreamCredentials(t *testing.T) {
	db, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	rt.Config.Limits.Upload = 1 << 20
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "creds")
	tok := member(t, st, a, p, permission.All)

	// A gem source behind basic auth, as Sidekiq Pro's.
	gems := &authUpstream{want: "Basic MWM6MTIzNDU2Nw==", files: map[string]string{"/versions": "created_at: 2026-01-01\n---\n"},
		sent: map[string]string{}}
	gemSrv := httptest.NewServer(gems)
	defer gemSrv.Close()

	withCreds := strings.Replace(gemSrv.URL, "http://", "http://1c:1234567@", 1)
	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "pro", "type": "gem",
		"visibility": "public", "upstream": withCreds})
	if code != http.StatusCreated {
		t.Fatalf("create with credentials in the address: %d %v", code, out)
	}

	_, raw := a.raw("GET", "/api/v1/repos/pro", tok, p.ID, nil)
	if strings.Contains(string(raw), "1234567") || !strings.Contains(string(raw), `"url":"`+gemSrv.URL+`"`) ||
		!strings.Contains(string(raw), `"username":"1c"`) || !strings.Contains(string(raw), `"has_password":true`) {
		t.Errorf("the repository answered: %s", raw)
	}

	if code, body := send(t, srv, "GET", "/r/"+p.Name+"/pro/versions", nil, nil); code != http.StatusOK ||
		!strings.HasPrefix(string(body), "created_at") {
		t.Errorf("versions through the mirror: %d %s", code, body)
	}

	_, raw = a.raw("GET", "/api/v1/repos/pro/setup", tok, p.ID, nil)
	if !strings.Contains(string(raw), "mirror."+gemSrv.URL) || strings.Contains(string(raw), "1234567") {
		t.Errorf("the steps of a private gem source: %s", raw)
	}

	if code, body := a.raw("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "both", "type": "gem",
		"upstream": withCreds, "upstream_password": "x"}); code != http.StatusBadRequest || strings.Contains(string(body), "1234567") {
		t.Errorf("credentials both in the address and given: %d %s", code, body)
	}

	if code, body := a.raw("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "bad", "type": "gem",
		"upstream": "ftp://1c:1234567@gems.example.com"}); code != http.StatusBadRequest || strings.Contains(string(body), "1234567") {
		t.Errorf("a refused address with a password: %d %s", code, body)
	}

	var leaked int
	must(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_log WHERE detail::text LIKE '%1234567%'
		OR summary LIKE '%1234567%' OR error LIKE '%1234567%'`).Scan(&leaked))
	if leaked != 0 {
		t.Errorf("the password is in %d audit entries", leaked)
	}

	// A private npm registry as GitHub's: a token alone, sent as a bearer, tarballs on paths of its own. A copy listed
	// on another host is fetched without it.
	cdn := &authUpstream{files: map[string]string{"/other/b.tgz": "B"}, sent: map[string]string{}}
	cdnSrv := httptest.NewServer(cdn)
	defer cdnSrv.Close()

	npmUp := &authUpstream{want: "Bearer ghp_secret", sent: map[string]string{}}
	npmSrv := httptest.NewServer(npmUp)
	defer npmSrv.Close()

	doc := `{"name":"@acme/%s","dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"name":"@acme/%s","version":"1.0.0",` +
		`"dist":{"tarball":"%s"}}}}`
	npmUp.files = map[string]string{
		"/@acme%2fa":                  fmt.Sprintf(doc, "a", "a", npmSrv.URL+"/download/@acme/a/1.0.0/abc"),
		"/download/@acme/a/1.0.0/abc": "A",
		"/@acme%2fb":                  fmt.Sprintf(doc, "b", "b", cdnSrv.URL+"/other/b.tgz"),
	}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gh", "type": "npm",
		"visibility": "public", "upstream": npmSrv.URL, "upstream_password": "ghp_secret"}); code != http.StatusCreated {
		t.Fatalf("create an npm mirror with a token: %d %v", code, out)
	}

	base := "/r/" + p.Name + "/gh/"
	code, body := send(t, srv, "GET", base+"@acme%2fa", nil, nil)
	if code != http.StatusOK || !strings.Contains(string(body), base+`@acme/a/-/a-1.0.0.tgz"`) ||
		strings.Contains(string(body), "/download/") {
		t.Fatalf("the document: %d %s", code, body)
	}

	if code, body := send(t, srv, "GET", base+"@acme/a/-/a-1.0.0.tgz", nil, nil); code != http.StatusOK || string(body) != "A" {
		t.Errorf("a tarball on a path of the registry's own: %d %s", code, body)
	}

	if code, body := send(t, srv, "GET", base+"@acme/b/-/b-1.0.0.tgz", nil, nil); code != http.StatusOK || string(body) != "B" {
		t.Errorf("a tarball on another host: %d %s", code, body)
	}

	if got := cdn.got("/other/b.tgz"); got != "" {
		t.Errorf("another host was sent the credential %q", got)
	}
}
