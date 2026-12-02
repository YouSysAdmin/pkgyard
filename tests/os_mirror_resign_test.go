package tests

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// An apt mirror that signs again: the upstream's InRelease and Release.gpg checked against the keys it signs with,
// then served signed by the repository's own key, which the mirror serves at its root. An index the upstream's keys
// did not sign is refused, never signed. The steps add the mirror as a repository trusting its key.
func TestOSMirrorResign(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "resign")
	tok := member(t, st, a, p, permission.All)

	upKey, err := pgp.Generate("upstream", "up@example.com", pgp.Ed25519)
	must(t, err)
	forger, err := pgp.Generate("forger", "forger@example.com", pgp.Ed25519)
	must(t, err)
	upPublic, err := upKey.PublicArmored()
	must(t, err)

	release := []byte("Origin: acme\nSuite: trixie\nSHA256:\n 00 1 main/binary-amd64/Packages\n")
	signer := upKey
	upstream := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/r/acme/kit/apt/dists/trixie/InRelease":
			signed, _ := signer.ClearSign(release)
			_, _ = w.Write(signed)
		case "/r/acme/kit/apt/dists/trixie/Release":
			_, _ = w.Write(release)
		case "/r/acme/kit/apt/dists/trixie/Release.gpg":
			sig, _ := signer.DetachSign(release)
			_, _ = w.Write(sig)
		case "/r/acme/kit/key.asc":
			_, _ = w.Write([]byte(upPublic))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}}
	upstreamSrv := httptest.NewServer(upstream)
	defer upstreamSrv.Close()

	base := upstreamSrv.URL + "/r/acme/kit/apt"
	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "kit", "visibility": "public",
		"upstream": base, "upstream_format": "apt", "resign": true}); code != http.StatusBadRequest {
		t.Errorf("signing again without the upstream's key: %d %v", code, out)
	}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "alpine", "visibility": "public",
		"upstream": base, "upstream_format": "apk", "resign": true, "upstream_key": upPublic}); code != http.StatusBadRequest {
		t.Errorf("an apk mirror checking with an OpenPGP key: %d %v", code, out)
	}

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "kit", "visibility": "public",
		"upstream": base, "upstream_format": "apt", "resign": true,
		"upstream_key_url": upstreamSrv.URL + "/r/acme/kit/key.asc"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out = a.call("GET", "/api/v1/repos/kit", tok, p.ID, nil)
	repo, _ := out["repo"].(map[string]any)
	up, _ := out["upstream"].(map[string]any)
	fingerprint, _ := repo["signing_key_fingerprint"].(string)
	if up["resign"] != true || fingerprint == "" || !strings.Contains(fmt.Sprint(up["key_fingerprints"]), upKey.Fingerprint()) {
		t.Fatalf("the mirror: %v", out)
	}

	// Whoever sets up a mirror that signs again chooses what a project key signs: repos:write alone is refused.
	low := member(t, st, a, p, string(permission.Of(permission.ResourceRepos, permission.ActionRead)),
		string(permission.Of(permission.ResourceRepos, permission.ActionWrite)))
	for _, body := range []map[string]any{
		{"name": "evil", "visibility": "public", "upstream": base, "upstream_format": "apt", "resign": true,
			"upstream_key": upPublic},
		{"name": "evil", "visibility": "public", "upstream": base, "upstream_format": "apt", "resign": true,
			"upstream_key": upPublic, "signing_key": "default"},
	} {
		if code, out := a.call("POST", "/api/v1/repos", low, p.ID, body); code != http.StatusForbidden {
			t.Errorf("a resigning mirror made with repos:write alone: %d %v", code, out)
		}
	}

	for _, body := range []map[string]any{{"upstream_key": upPublic}, {"signing_key": "default"},
		{"upstream": base}, {"resign": true}} {
		if code, out := a.call("PATCH", "/api/v1/repos/kit", low, p.ID, body); code != http.StatusForbidden {
			t.Errorf("%v on a resigning mirror with repos:write alone: %d %v", body, code, out)
		}
	}

	if code, out := a.call("POST", "/api/v1/repos", low, p.ID, map[string]any{"name": "plain", "visibility": "public",
		"upstream": base, "upstream_format": "apt"}); code != http.StatusCreated {
		t.Errorf("a mirror that does not sign again, with repos:write: %d %v", code, out)
	}

	get := func(path string) (int, []byte) {
		t.Helper()
		resp, err := srv.App().Test(httptest.NewRequest("GET", "/r/"+p.Name+"/kit/"+path, nil))
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, b
	}

	code, key := get("key.asc")
	if code != http.StatusOK {
		t.Fatalf("the mirror's key: %d %s", code, key)
	}

	own, err := pgp.ParseKeyring(key)
	must(t, err)
	if own.Fingerprints()[0] != fingerprint {
		t.Errorf("the key served is %v, the repository's %s", own.Fingerprints(), fingerprint)
	}

	code, inRelease := get("apt/dists/trixie/InRelease")
	if code != http.StatusOK {
		t.Fatalf("InRelease: %d %s", code, inRelease)
	}

	text, err := own.VerifyClearSigned(inRelease)
	if err != nil || !strings.Contains(string(text), "Suite: trixie") {
		t.Errorf("InRelease is not signed by the mirror's key: %v %s", err, inRelease)
	}

	code, sig := get("apt/dists/trixie/Release.gpg")
	if code != http.StatusOK || own.Verify(release, sig) != nil {
		t.Errorf("Release.gpg is not the mirror's signature of the Release: %d %s", code, sig)
	}

	// The mirror trusts other keys: what the old ones checked is not served signed again.
	forgerPublic, err := forger.PublicArmored()
	must(t, err)
	if code, out := a.call("PATCH", "/api/v1/repos/kit", tok, p.ID, map[string]any{"upstream_key": forgerPublic}); code != http.StatusOK {
		t.Fatalf("another upstream key: %d %v", code, out)
	}

	if code, body := get("apt/dists/trixie/InRelease"); code != http.StatusBadGateway {
		t.Errorf("an InRelease checked by the keys trusted before: %d %s", code, body)
	}

	if code, out := a.call("PATCH", "/api/v1/repos/kit", tok, p.ID, map[string]any{"upstream_key": upPublic}); code != http.StatusOK {
		t.Fatalf("the upstream's key again: %d %v", code, out)
	}

	// The upstream signs with another key: nothing is signed again, the machines keep what they had.
	signer = forger
	_, _ = a.call("DELETE", "/api/v1/repos/kit/cache", tok, p.ID, nil)
	if code, body := get("apt/dists/trixie/InRelease"); code != http.StatusBadGateway {
		t.Errorf("an InRelease of another key: %d %s", code, body)
	}

	if code, body := get("apt/dists/trixie/Release.gpg"); code != http.StatusBadGateway {
		t.Errorf("a Release.gpg of another key: %d %s", code, body)
	}

	// The steps trust the mirror's key and add it as a repository, the upstream's sources left alone.
	_, out = a.call("GET", "/api/v1/repos/kit/setup?dist=trixie", tok, p.ID, nil)
	steps := fmt.Sprint(out["steps"])
	if out["mode"] != "add" || !strings.Contains(steps, "/r/"+p.Name+"/kit/key.gpg") ||
		!strings.Contains(steps, "deb [signed-by=/etc/apt/keyrings/"+p.Name+"-kit.gpg]") ||
		!strings.Contains(steps, "/kit/apt/ trixie main") {
		t.Errorf("the steps: %v", out)
	}

	if code, _ := a.call("GET", "/api/v1/repos/kit/setup?mode=replace", tok, p.ID, nil); code != http.StatusBadRequest {
		t.Errorf("the steps replacing the upstream: %d", code)
	}

	// Signing again stops: the upstream's indexes are served as it signed them, the key no more.
	if code, out := a.call("PATCH", "/api/v1/repos/kit", tok, p.ID, map[string]any{"resign": false}); code != http.StatusOK {
		t.Fatalf("stop signing again: %d %v", code, out)
	}

	if code, body := get("apt/dists/trixie/InRelease"); code != http.StatusOK || !strings.Contains(string(body), "Suite: trixie") {
		t.Errorf("InRelease as the upstream signed it: %d %s", code, body)
	}

	if code, _ := get("key.asc"); code != http.StatusNotFound {
		t.Errorf("the key of a mirror that does not sign: %d", code)
	}
}
