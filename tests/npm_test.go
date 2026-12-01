package tests

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// npmUpstream is a registry as registry.npmjs.org answers: documents with absolute tarball URLs, the abbreviated
// one by its media type, and the tarballs.
type npmUpstream struct {
	mu    sync.Mutex
	url   string
	asked map[string]int
	audit string
}

func (u *npmUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	u.asked[r.URL.EscapedPath()]++
	u.mu.Unlock()

	switch r.URL.EscapedPath() {
	case "/lodash", "/leftpad", "/@acme%2fother":
		name, _ := strings.CutPrefix(strings.Replace(r.URL.EscapedPath(), "%2f", "/", 1), "/")
		doc := fmt.Sprintf(`{"name":%q,"dist-tags":{"latest":"9.0.0"},"versions":{"9.0.0":{"name":%q,"version":"9.0.0","dist":{"tarball":"%s/%s/-/%s-9.0.0.tgz"}}}}`,
			name, name, u.url, name, path.Base(name))
		if strings.Contains(r.Header.Get("Accept"), "vnd.npm.install-v1+json") {
			w.Header().Set("Content-Type", "application/vnd.npm.install-v1+json")
		}

		_, _ = w.Write([]byte(doc))
	case "/lodash/-/lodash-9.0.0.tgz":
		_, _ = w.Write([]byte("LODASH TARBALL"))
	case "/-/v1/search":
		_, _ = w.Write([]byte(`{"objects":[{"package":{"name":"lodash","version":"9.0.0"}},{"package":{"name":"@acme/other","version":"1.0.0"}}]}`))
	case "/-/npm/v1/security/advisories/bulk":
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.audit = string(b)
		u.mu.Unlock()
		_, _ = w.Write([]byte(`{"lodash":[{"id":1,"severity":"high"}]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (u *npmUpstream) times(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.asked[path]
}

// publishBody is what npm publish sends for one version.
func publishBody(name, version string, tarball []byte, tags map[string]string) []byte {
	sum := sha512.Sum512(tarball)
	base := path.Base(name)
	body, _ := json.Marshal(map[string]any{
		"_id": name, "name": name, "dist-tags": tags,
		"versions": map[string]any{version: map[string]any{"name": name, "version": version, "description": "a test",
			"dependencies": map[string]string{"lodash": "^9.0.0"}, "readme": "long",
			"dist": map[string]any{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}}},
		"_attachments": map[string]any{base + "-" + version + ".tgz": map[string]any{
			"content_type": "application/octet-stream", "length": len(tarball),
			"data": base64.StdEncoding.EncodeToString(tarball)}},
	})

	return body
}

// A repository's npm registry takes npm publish, serves the document and the tarball, its dist-tags, and with an
// upstream every other package through the mirror, the tarball URLs pointed at it. A name held and a private scope
// never reach the upstream.
func TestNPMRegistry(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	rt.Config.Limits.Upload = 1 << 20
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "npm")
	tok := member(t, st, a, p, permission.All)

	up := &npmUpstream{asked: map[string]int{}}
	upstream := httptest.NewServer(up)
	defer upstream.Close()
	up.url = upstream.URL

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "js", "type": "npm",
		"visibility": "public", "upstream": upstream.URL, "upstream_private": []string{"@acme"}}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, _ := send(t, srv, "POST", "/api/v1/repos/js/packages", bytes.NewReader([]byte("x")), auth); code != http.StatusBadRequest {
		t.Errorf("an upload to an npm repository through the API: %d", code)
	}

	_, out := a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writeTok, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "cleanup", "permission": "delete"})
	deleteTok, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "machines", "permission": "read"})
	reader, _ := out["secret"].(string)

	base := "/r/" + p.Name + "/js/"
	call := func(method, path, token string, body []byte, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, base+path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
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

	tarball := []byte("HELLO TARBALL")
	if code, _, body := call("PUT", "@acme%2fhello", "", publishBody("@acme/hello", "1.0.0", tarball, nil), nil); code != http.StatusUnauthorized {
		t.Errorf("publish without a token: %d %s", code, body)
	}

	if code, _, body := call("PUT", "@acme%2fhello", reader, publishBody("@acme/hello", "1.0.0", tarball, nil), nil); code != http.StatusUnauthorized {
		t.Errorf("publish with a read token: %d %s", code, body)
	}

	if code, _, body := call("PUT", "@acme%2fhello", writeTok, publishBody("@acme/hello", "1.0.0", tarball, map[string]string{"latest": "1.0.0"}), nil); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}

	if code, _, _ := call("PUT", "@acme%2fhello", writeTok, publishBody("@acme/hello", "1.0.0", tarball, nil), nil); code != http.StatusConflict {
		t.Errorf("the same version again: %d", code)
	}

	bad := publishBody("@acme/hello", "1.0.1", tarball, nil)
	bad = bytes.Replace(bad, []byte("sha512-"), []byte("sha512-x"), 1)
	if code, _, _ := call("PUT", "@acme%2fhello", writeTok, bad, nil); code != http.StatusBadRequest {
		t.Errorf("a tarball its integrity does not name: %d", code)
	}

	// A dist-tag that would be refused is refused before the version is stored.
	if code, _, _ := call("PUT", "@acme%2fhello", writeTok, publishBody("@acme/hello", "1.0.2", tarball,
		map[string]string{"_next": "1.0.2"}), nil); code != http.StatusBadRequest {
		t.Errorf("a dist-tag npm does not take: %d", code)
	}

	if code, _, _ := call("GET", "@acme%2fhello/-/hello-1.0.2.tgz", "", nil, nil); code != http.StatusNotFound {
		t.Errorf("a version refused for its dist-tag was stored: %d", code)
	}

	// The document, whole and abbreviated, the tarball where the document says.
	code, h, body := call("GET", "@acme%2fhello", "", nil, nil)
	var doc struct {
		DistTags map[string]string `json:"dist-tags"`
		Versions map[string]struct {
			Readme string `json:"readme"`
			Dist   struct {
				Tarball   string `json:"tarball"`
				Integrity string `json:"integrity"`
				Shasum    string `json:"shasum"`
			} `json:"dist"`
		} `json:"versions"`
		Time map[string]string `json:"time"`
	}
	must(t, json.Unmarshal(body, &doc))
	v := doc.Versions["1.0.0"]
	sum := sha512.Sum512(tarball)
	if code != http.StatusOK || doc.DistTags["latest"] != "1.0.0" || v.Readme != "long" || doc.Time["1.0.0"] == "" ||
		v.Dist.Integrity != "sha512-"+base64.StdEncoding.EncodeToString(sum[:]) ||
		!strings.HasSuffix(v.Dist.Tarball, base+"@acme/hello/-/hello-1.0.0.tgz") {
		t.Fatalf("document: %d %s", code, body)
	}

	if code, _, _ := call("GET", "@acme%2fhello", "", nil, map[string]string{"If-None-Match": h.Get("ETag")}); code != http.StatusNotModified {
		t.Errorf("a client holding the document: %d", code)
	}

	code, h, body = call("GET", "@acme/hello", "", nil, map[string]string{"Accept": "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8"})
	if code != http.StatusOK || !strings.Contains(h.Get("Content-Type"), "vnd.npm.install-v1+json") ||
		strings.Contains(string(body), "readme") || !strings.Contains(string(body), `"dependencies"`) {
		t.Errorf("abbreviated: %d %s %s", code, h.Get("Content-Type"), body)
	}

	if code, _, body := call("GET", "@acme/hello/-/hello-1.0.0.tgz", "", nil, nil); code != http.StatusOK || !bytes.Equal(body, tarball) {
		t.Errorf("tarball: %d %q", code, body)
	}

	// dist-tags as npm dist-tag sets them.
	if code, _, body := call("PUT", "-/package/@acme%2fhello/dist-tags/beta", writeTok, []byte(`"1.0.0"`), nil); code != http.StatusCreated {
		t.Errorf("dist-tag add: %d %s", code, body)
	}

	if code, _, body := call("GET", "-/package/@acme%2fhello/dist-tags", "", nil, nil); code != http.StatusOK || !strings.Contains(string(body), `"beta":"1.0.0"`) {
		t.Errorf("dist-tag ls: %d %s", code, body)
	}

	// A tag is removed with delete, as a version is.
	if code, _, _ := call("DELETE", "-/package/@acme%2fhello/dist-tags/beta", writeTok, nil, nil); code != http.StatusUnauthorized {
		t.Errorf("dist-tag rm with a write token: %d", code)
	}

	if code, _, body := call("DELETE", "-/package/@acme%2fhello/dist-tags/beta", deleteTok, nil, nil); code >= 300 {
		t.Errorf("dist-tag rm: %d %s", code, body)
	}

	if code, _, body := call("GET", "-/whoami", writeTok, nil, nil); code != http.StatusOK || !strings.Contains(string(body), "username") {
		t.Errorf("whoami: %d %s", code, body)
	}

	// Another package comes from the upstream, its tarball through here, once.
	code, _, body = call("GET", "lodash", "", nil, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"tarball":"http://example.com`+base+`lodash/-/lodash-9.0.0.tgz"`) {
		t.Errorf("upstream document: %d %s", code, body)
	}

	for range 2 {
		if code, _, body := call("GET", "lodash/-/lodash-9.0.0.tgz", "", nil, nil); code != http.StatusOK || string(body) != "LODASH TARBALL" {
			t.Errorf("upstream tarball: %d %q", code, body)
		}
	}

	if n := up.times("/lodash/-/lodash-9.0.0.tgz"); n != 1 {
		t.Errorf("the tarball asked of the upstream %d times", n)
	}

	// A private scope, and a name held, never reach the upstream though it has them.
	if code, _, _ := call("GET", "@acme%2fother", "", nil, nil); code != http.StatusNotFound || up.times("/@acme%2fother") != 0 {
		t.Errorf("a private scope: %d, upstream asked %d times", code, up.times("/@acme%2fother"))
	}

	if code, _, _ := call("PUT", "leftpad", writeTok, publishBody("leftpad", "1.0.0", []byte("MINE"), nil), nil); code != http.StatusCreated {
		t.Fatalf("publish leftpad: %d", code)
	}

	if code, _, body := call("GET", "leftpad", "", nil, nil); code != http.StatusOK || strings.Contains(string(body), `"version":"9.0.0"`) || up.times("/leftpad") != 0 {
		t.Errorf("a name held: %d %s, upstream asked %d times", code, body, up.times("/leftpad"))
	}

	if code, _, _ := call("GET", "leftpad/-/leftpad-9.0.0.tgz", "", nil, nil); code != http.StatusNotFound {
		t.Errorf("an upstream version of a name held: %d", code)
	}

	// npm unpublish of one version: the document read for writing, written back without it, its tarball deleted.
	if code, _, _ := call("PUT", "@acme%2fhello", writeTok, publishBody("@acme/hello", "1.1.0", []byte("HELLO 1.1"), nil), nil); code != http.StatusCreated {
		t.Fatalf("publish 1.1.0: %d", code)
	}

	_, _, body = call("GET", "@acme%2fhello?write=true", writeTok, nil, nil)
	var forWrite map[string]any
	must(t, json.Unmarshal(body, &forWrite))
	revision, _ := forWrite["_rev"].(string)
	versions := forWrite["versions"].(map[string]any)
	delete(versions, "1.0.0")
	forWrite["dist-tags"] = map[string]string{"latest": "1.1.0"}
	back, _ := json.Marshal(forWrite)
	if code, _, _ := call("PUT", "@acme%2fhello/-rev/"+revision, writeTok, back, nil); code != http.StatusUnauthorized {
		t.Errorf("unpublish with a write token: %d", code)
	}

	// Written back against another revision, a version published since the read, nothing is removed.
	if code, _, _ := call("PUT", "@acme%2fhello/-rev/1-stale", deleteTok, back, nil); code != http.StatusConflict {
		t.Errorf("write back against a stale revision: %d", code)
	}

	if code, _, _ := call("PUT", "@acme%2fhello/-rev/"+revision, deleteTok, []byte(`{"_rev":"`+revision+`"}`), nil); code != http.StatusBadRequest {
		t.Errorf("a document without its versions: %d", code)
	}

	if code, _, _ := call("GET", "@acme%2fhello/-/hello-1.0.0.tgz", "", nil, nil); code != http.StatusOK {
		t.Errorf("a refused write back removed 1.0.0: %d", code)
	}

	if code, _, body := call("PUT", "@acme%2fhello/-rev/"+revision, deleteTok, back, nil); code != http.StatusOK {
		t.Fatalf("write back: %d %s", code, body)
	}

	if code, _, _ := call("DELETE", "@acme%2fhello/-/hello-1.0.0.tgz/-rev/"+revision, deleteTok, nil, nil); code != http.StatusOK {
		t.Errorf("the tarball: %d", code)
	}

	_, _, body = call("GET", "@acme%2fhello", "", nil, nil)
	if strings.Contains(string(body), `"1.0.0"`) || !strings.Contains(string(body), `"latest":"1.1.0"`) ||
		strings.Contains(string(body), `"beta"`) {
		t.Errorf("after unpublishing 1.0.0: %s", body)
	}

	if code, _, _ := call("GET", "lodash?write=true", writeTok, nil, nil); code != http.StatusNotFound {
		t.Errorf("a name not held read for writing: %d", code)
	}

	// Search: the packages held, then the upstream's less the private names.
	_, _, body = call("GET", "-/v1/search?text=", "", nil, nil)
	if !strings.Contains(string(body), `"@acme/hello"`) || !strings.Contains(string(body), `"lodash"`) ||
		strings.Contains(string(body), "@acme/other") {
		t.Errorf("search: %s", body)
	}

	// Audit goes to the upstream without the names held or private.
	audit := []byte(`{"lodash":["9.0.0"],"@acme/hello":["1.1.0"],"@acme/secret":["1.0.0"],"leftpad":["1.0.0"]}`)
	if code, _, body := call("POST", "-/npm/v1/security/advisories/bulk", "", audit, map[string]string{"Content-Type": "application/json"}); code != http.StatusOK ||
		!strings.Contains(string(body), "severity") {
		t.Errorf("audit: %d %s", code, body)
	}

	if up.audit != `{"lodash":["9.0.0"]}` {
		t.Errorf("the upstream was told of %s", up.audit)
	}

	// npm unpublish of a whole package: what is left of leftpad goes, the upstream's is served for the name again.
	if code, _, _ := call("DELETE", "leftpad/-rev/1-x", deleteTok, nil, nil); code != http.StatusConflict {
		t.Errorf("unpublish leftpad against a stale revision: %d", code)
	}

	_, _, body = call("GET", "leftpad?write=true", deleteTok, nil, nil)
	var leftpad map[string]any
	must(t, json.Unmarshal(body, &leftpad))
	if code, _, _ := call("DELETE", "leftpad/-rev/"+fmt.Sprint(leftpad["_rev"]), deleteTok, nil, nil); code != http.StatusOK {
		t.Fatalf("unpublish leftpad: %d", code)
	}

	if _, _, body := call("GET", "leftpad", "", nil, nil); !strings.Contains(string(body), `"version":"9.0.0"`) {
		t.Errorf("leftpad after its unpublish: %s", body)
	}

	// The repository holds npm, its steps point npm at it with the token's line.
	_, setup := a.call("GET", "/api/v1/repos/js/setup", tok, p.ID, nil)
	steps := fmt.Sprint(setup["steps"])
	if !strings.Contains(steps, "npm config set registry http://example.com"+base) || !strings.Contains(steps, ":_authToken <TOKEN>") {
		t.Errorf("setup: %v", steps)
	}
}
