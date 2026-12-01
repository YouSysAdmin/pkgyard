package tests

import (
	"bytes"
	"crypto/md5" //nolint:gosec // the compact index's own digest.
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A gem repository without an upstream is a private source: gem push with a write token as the API key, a version
// once, the compact index built from the gems with its digests and ranges, gem yank.
func TestPrivateGems(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "gems")
	tok := member(t, st, a, p, permission.All)

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem", "visibility": "public"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writer, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "cleanup", "permission": "delete"})
	deleter, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "machines", "permission": "read"})
	reader, _ := out["secret"].(string)

	base := "/r/" + p.Name + "/gems/"
	call := func(method, path, key string, body io.Reader, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, base+path, body)
		if key != "" {
			req.Header.Set("Authorization", key)
		}

		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := srv.App().Test(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, resp.Header, b
	}

	gem123, err := os.ReadFile("../internal/domain/gem/testdata/hello-pkgyard-1.2.3.gem")
	must(t, err)
	gem130, err := os.ReadFile("../internal/domain/gem/testdata/hello-pkgyard-1.3.0.gem")
	must(t, err)

	if code, _, body := call("POST", "api/v1/gems", reader, bytes.NewReader(gem123), nil); code != http.StatusUnauthorized {
		t.Errorf("push with a read token: %d %s", code, body)
	}

	if code, _, body := call("POST", "api/v1/gems", writer, bytes.NewReader(gem123), nil); code != http.StatusOK ||
		string(body) != "Successfully registered gem: hello-pkgyard (1.2.3)" {
		t.Fatalf("push: %d %s", code, body)
	}

	if code, _, _ := call("POST", "api/v1/gems", writer, bytes.NewReader(gem123), nil); code != http.StatusConflict {
		t.Errorf("the same version again: %d", code)
	}

	if code, _, _ := call("POST", "api/v1/gems", writer, strings.NewReader("not a gem"), nil); code != http.StatusUnprocessableEntity {
		t.Errorf("not a gem: %d", code)
	}

	if code, _, _ := call("POST", "api/v1/gems", writer, bytes.NewReader(gem130), nil); code != http.StatusOK {
		t.Fatalf("push 1.3.0: %d", code)
	}

	// The compact index.
	sum := sha256.Sum256(gem123)
	_, _, info := call("GET", "info/hello-pkgyard", "", nil, nil)
	if !strings.HasPrefix(string(info), "---\n1.2.3 rack:>= 2.0&< 4|checksum:"+hex.EncodeToString(sum[:])+",ruby:>= 3.0\n1.3.0 ") {
		t.Errorf("info:\n%s", info)
	}

	infoSum := md5.Sum(info) //nolint:gosec // see the import.
	code, h, versions := call("GET", "versions", "", nil, nil)
	if code != http.StatusOK || !strings.Contains(string(versions), "\n---\nhello-pkgyard 1.2.3,1.3.0 "+hex.EncodeToString(infoSum[:])+"\n") ||
		h.Get("Repr-Digest") == "" || h.Get("ETag") == "" {
		t.Errorf("versions: %d %v\n%s", code, h, versions)
	}

	if code, _, body := call("GET", "versions", "", nil, map[string]string{"Range": "bytes=10-"}); code != http.StatusPartialContent ||
		!bytes.Equal(body, versions[10:]) {
		t.Errorf("an append: %d", code)
	}

	if code, _, _ := call("GET", "versions", "", nil, map[string]string{"If-None-Match": h.Get("ETag")}); code != http.StatusNotModified {
		t.Errorf("a client holding it: %d", code)
	}

	if _, _, names := call("GET", "names", "", nil, nil); string(names) != "---\nhello-pkgyard\n" {
		t.Errorf("names: %q", names)
	}

	if code, _, body := call("GET", "gems/hello-pkgyard-1.2.3.gem", "", nil, nil); code != http.StatusOK || !bytes.Equal(body, gem123) {
		t.Errorf("the gem: %d", code)
	}

	// gem yank sends a form, and takes a token that deletes.
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if code, _, _ := call("DELETE", "api/v1/gems/yank", writer, strings.NewReader("gem_name=hello-pkgyard&version=1.2.3"), form); code != http.StatusUnauthorized {
		t.Errorf("yank with a write token: %d", code)
	}

	if code, _, body := call("DELETE", "api/v1/gems/yank", deleter, strings.NewReader("gem_name=hello-pkgyard&version=1.2.3"), form); code != http.StatusOK {
		t.Fatalf("yank: %d %s", code, body)
	}

	if _, _, info := call("GET", "info/hello-pkgyard", "", nil, nil); strings.Contains(string(info), "1.2.3") {
		t.Errorf("a yanked version still listed:\n%s", info)
	}

	// The setup is Bundler's source block and gem push.
	_, setup := a.call("GET", "/api/v1/repos/gems/setup", tok, p.ID, nil)
	steps := fmt.Sprint(setup["steps"])
	if !strings.Contains(steps, `source "http://example.com`+base+`" do`) || !strings.Contains(steps, "gem push --host http://example.com"+strings.TrimSuffix(base, "/")+" ") {
		t.Errorf("setup: %v", steps)
	}

	// A mirror takes no push, and a source holding gems gets no upstream.
	if code, _ := a.raw("PATCH", "/api/v1/repos/gems", tok, p.ID, map[string]any{"upstream": "https://rubygems.org"}); code != http.StatusBadRequest {
		t.Errorf("an upstream over pushed gems: %d", code)
	}

	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "mirror", "type": "gem", "upstream": "https://rubygems.org"})
	req := httptest.NewRequest("POST", "/r/"+p.Name+"/mirror/api/v1/gems", bytes.NewReader(gem123))
	req.Header.Set("Authorization", writer)
	resp, err := srv.App().Test(req)
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a push to a mirror: %d", resp.StatusCode)
	}
}
