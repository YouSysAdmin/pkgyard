package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// gemUpstream is a RubyGems source as rubygems.org answers: ETag and Repr-Digest on the index, 304 to a client
// holding the ETag, 404 for what it does not have.
type gemUpstream struct {
	mu       sync.Mutex
	files    map[string]string
	asked    map[string]int
	ifNone   map[string]string
	failing  atomic.Bool
	slowness time.Duration
}

func (u *gemUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	time.Sleep(u.slowness)
	u.mu.Lock()
	path := strings.TrimPrefix(r.URL.Path, "/")
	u.asked[path]++
	u.ifNone[path] = r.Header.Get("If-None-Match")
	body, ok := u.files[path]
	u.mu.Unlock()

	switch {
	case u.failing.Load():
		w.WriteHeader(http.StatusBadGateway)
	case !ok:
		w.WriteHeader(http.StatusNotFound)
	default:
		sum := sha256.Sum256([]byte(body))
		etag := fmt.Sprintf(`"%x"`, sum[:8])
		w.Header().Set("ETag", etag)
		w.Header().Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)

			return
		}

		_, _ = w.Write([]byte(body))
	}
}

func (u *gemUpstream) times(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.asked[path]
}

func (u *gemUpstream) set(path, body string) {
	u.mu.Lock()
	u.files[path] = body
	u.mu.Unlock()
}

// A repository mirroring a gem source fetches a path once, serves it from its cache with the upstream's headers,
// answers ranges and 304s, asks again with the ETag once stale, serves what it has while the upstream fails, and
// reaches nothing of the upstream but the indexes and the gems.
func TestGemMirror(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	rt.Config.Limits.Upload = 1 << 20
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "mirror")
	tok := member(t, st, a, p, permission.All)

	versions := "created_at: 2026-01-01\n---\nrack 3.1.8 abc\n"
	up := &gemUpstream{files: map[string]string{"versions": versions, "info/rack": "---\n3.1.8 |checksum:abc\n",
		"gems/rack-3.1.8.gem": "GEMBYTES"}, asked: map[string]int{}, ifNone: map[string]string{}}
	upstream := httptest.NewServer(up)
	defer upstream.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem",
		"visibility": "public", "upstream": upstream.URL + "/"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	for name, body := range map[string]map[string]any{
		"not http":              {"upstream": "ftp://rubygems.org"},
		"a system setting":      {"architectures": []string{"amd64"}},
		"private names for gem": {"upstream_private": []string{"rack"}},
	} {
		if code, _ := a.raw("PATCH", "/api/v1/repos/gems", tok, p.ID, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}

	// A refused upstream leaves nothing stored, neither a new repository nor the rest of a change.
	if code, _ := a.raw("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems2", "type": "gem",
		"upstream": "ftp://rubygems.org"}); code != http.StatusBadRequest {
		t.Errorf("create with an upstream that is not http: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/repos/gems2", tok, p.ID, nil); code != http.StatusNotFound {
		t.Errorf("a repository refused at create was stored: %d", code)
	}

	if code, _ := a.raw("PATCH", "/api/v1/repos/gems", tok, p.ID, map[string]any{"name": "renamed",
		"upstream": "ftp://rubygems.org"}); code != http.StatusBadRequest {
		t.Errorf("rename with a bad upstream: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/repos/gems", tok, p.ID, nil); code != http.StatusOK {
		t.Errorf("a change refused for its upstream was stored: %d", code)
	}

	// An upstream is no system repository's, and a gem one takes no uploads.
	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "sys"})
	if code, _ := a.raw("PATCH", "/api/v1/repos/sys", tok, p.ID, map[string]any{"upstream": upstream.URL}); code != http.StatusBadRequest {
		t.Errorf("an upstream on a system repository: %d", code)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, _ := send(t, srv, "POST", "/api/v1/repos/gems/packages", bytes.NewReader([]byte("x")), auth); code != http.StatusBadRequest {
		t.Errorf("an upload to a gem repository: %d", code)
	}

	_, out := a.call("GET", "/api/v1/repos/gems", tok, p.ID, nil)
	repo, _ := out["repo"].(map[string]any)
	if repo["type"] != "gem" || fmt.Sprint(repo["formats"]) != "[gem]" || out["upstream"] == nil || repo["signing_key"] != "" {
		t.Fatalf("repository: %v", out)
	}

	base := "/r/" + p.Name + "/gems/"
	get := func(path string, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest("GET", base+path, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := srv.App().Test(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)

		return resp.StatusCode, resp.Header, b.Bytes()
	}

	// Fetched once, served from the cache after, with the upstream's headers.
	code, h, body := get("versions", nil)
	if code != http.StatusOK || string(body) != versions || h.Get("ETag") == "" || h.Get("Repr-Digest") == "" ||
		h.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("versions: %d %v %q", code, h, body)
	}

	etag := h.Get("ETag")
	if code, _, _ := get("versions", nil); code != http.StatusOK || up.times("versions") != 1 {
		t.Errorf("asked the upstream %d times", up.times("versions"))
	}

	// An append from where the client's copy ends, and a client holding it.
	if code, h, body := get("versions", map[string]string{"Range": "bytes=10-"}); code != http.StatusPartialContent ||
		string(body) != versions[10:] || h.Get("Content-Range") != fmt.Sprintf("bytes 10-%d/%d", len(versions)-1, len(versions)) {
		t.Errorf("range: %d %v %q", code, h, body)
	}

	if code, _, _ := get("versions", map[string]string{"Range": fmt.Sprintf("bytes=%d-", len(versions))}); code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("a range past the end: %d", code)
	}

	if code, _, _ := get("versions", map[string]string{"If-None-Match": etag}); code != http.StatusNotModified {
		t.Errorf("if-none-match: %d", code)
	}

	// Stale, it is asked for again with its ETag, a 304 keeps it.
	expire := func(path string) {
		t.Helper()
		e, err := st.Mirror.Entry(t.Context(), outRepoID(out), "gem", path)
		must(t, err)
		e.ExpiresAt = time.Now().Add(-time.Minute)
		must(t, st.Mirror.PutEntry(t.Context(), e, ""))
	}

	expire("versions")
	if code, _, body := get("versions", nil); code != http.StatusOK || string(body) != versions ||
		up.times("versions") != 2 || up.ifNone["versions"] != etag {
		t.Errorf("revalidated: %d %q, asked %d times with %q", code, body, up.times("versions"), up.ifNone["versions"])
	}

	// A change upstream is served once stale.
	versions2 := versions + "rake 13.2.1 def\n"
	up.set("versions", versions2)
	expire("versions")
	if _, _, body := get("versions", nil); string(body) != versions2 {
		t.Errorf("changed upstream: %q", body)
	}

	// The upstream failing, the copy is served.
	up.failing.Store(true)
	expire("versions")
	if code, _, body := get("versions", nil); code != http.StatusOK || string(body) != versions2 {
		t.Errorf("stale while the upstream fails: %d %q", code, body)
	}

	if code, _, _ := get("info/rails", nil); code != http.StatusBadGateway {
		t.Errorf("nothing cached and the upstream failing: %d", code)
	}

	up.failing.Store(false)

	// A gem never changes, so it is never asked for again.
	if code, _, body := get("gems/rack-3.1.8.gem", nil); code != http.StatusOK || string(body) != "GEMBYTES" {
		t.Fatalf("gem: %d %q", code, body)
	}

	expire("gems/rack-3.1.8.gem")
	if _, _, _ = get("gems/rack-3.1.8.gem", nil); up.times("gems/rack-3.1.8.gem") != 1 {
		t.Errorf("an immutable gem asked for again")
	}

	// A 404 is remembered, and a path that is no index nor gem never reaches the upstream.
	for range 2 {
		if code, _, _ := get("info/nope", nil); code != http.StatusNotFound {
			t.Errorf("missing gem: %d", code)
		}
	}

	if up.times("info/nope") != 1 {
		t.Errorf("a 404 asked for %d times", up.times("info/nope"))
	}

	if code, _, _ := get("api/v1/gems", nil); code != http.StatusNotFound || up.times("api/v1/gems") != 0 {
		t.Errorf("a path outside the policy: %d", code)
	}

	// Clients asking for the same new path at once ask the upstream once.
	up.set("info/rake", "---\n13.2.1 |checksum:def\n")
	up.slowness = 200 * time.Millisecond
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { get("info/rake", nil) })
	}

	wg.Wait()
	up.slowness = 0
	if n := up.times("info/rake"); n != 1 {
		t.Errorf("eight clients asked the upstream %d times", n)
	}

	// The machine's steps are Bundler's mirror setting.
	_, setup := a.call("GET", "/api/v1/repos/gems/setup", tok, p.ID, nil)
	if !strings.Contains(fmt.Sprint(setup["steps"]), "bundle config set --global mirror.https://rubygems.org ") {
		t.Errorf("setup: %v", setup)
	}

	// What the cache holds is kept from the blob sweep, and dropped past the cap.
	e, _ := st.Mirror.Entry(t.Context(), outRepoID(out), "gem", "gems/rack-3.1.8.gem")
	ref, err := st.Publish.Referenced(t.Context(), []string{e.BlobHash})
	if err != nil || !ref[e.BlobHash] {
		t.Errorf("a cached blob is not referenced: %v", err)
	}

	if n, err := st.Mirror.Evict(t.Context(), time.Time{}, 1); err != nil || n == 0 {
		t.Errorf("evict: %d %v", n, err)
	}

	// Another upstream drops what was cached, it was another's.
	if code, _ := a.call("PATCH", "/api/v1/repos/gems", tok, p.ID, map[string]any{"upstream": upstream.URL + "/other"}); code != http.StatusOK {
		t.Fatalf("another upstream: %d", code)
	}

	if e, _ := st.Mirror.Entry(t.Context(), outRepoID(out), "gem", "versions"); e != nil {
		t.Errorf("the cache of the old upstream kept")
	}
}

// A private address is refused as an upstream unless allowed.
func TestMirrorRefusesPrivateUpstream(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout = 5 * time.Second
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "mirror-private")
	tok := member(t, st, a, p, permission.All)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer upstream.Close()

	_, _ = a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem", "visibility": "public",
		"upstream": upstream.URL})
	// Refused, the reason logged: the answer names neither the address nor why.
	if code, body := send(t, srv, "GET", "/r/"+p.Name+"/gems/versions", nil, nil); code != http.StatusBadGateway ||
		strings.Contains(string(body), upstream.URL) {
		t.Errorf("a loopback upstream: %d %s", code, body)
	}
}

// A mirror's package count is the packages it cached, a version each, never an index or a file beside a package, and
// its upstream still changes once it has some.
func TestMirrorPackageCount(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.AllowPrivate = true
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "mirror-count")
	tok := member(t, st, a, p, permission.All)

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem",
		"visibility": "public", "upstream": "http://127.0.0.1:1/"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	id := outRepoID(out)
	now := time.Now()
	put := func(format, path string, status int) {
		t.Helper()
		must(t, st.Mirror.PutEntry(t.Context(), &mirrormodel.Entry{RepoID: id, Format: format, Path: path,
			Status: status, Size: 10, FetchedAt: now, ExpiresAt: now, LastAccessAt: now}, ""))
	}

	for _, path := range []string{"gems/rack-3.1.8.gem", "gems/rack-3.1.7.gem"} {
		put("gem", path, http.StatusOK)
	}

	for _, path := range []string{"versions", "info/rack", "quick/Marshal.4.8/rack-3.1.8.gemspec.rz"} {
		put("gem", path, http.StatusOK)
	}

	put("gem", "gems/missing-1.0.gem", http.StatusNotFound)
	packages := map[string][]string{
		"npm":  {"tarball/lodash/-/lodash-4.17.21.tgz", "corgi/lodash", "packument/lodash"},
		"pypi": {"files/requests/requests-2.31.0-py3-none-any.whl", "files/requests/requests-2.31.0-py3-none-any.whl.metadata", "simple/requests/"},
		"apt":  {"pool/main/h/hello/hello_2.10-3_amd64.deb", "dists/bookworm/InRelease", "dists/bookworm/main/binary-amd64/by-hash/SHA256/ab"},
		"rpm":  {"Packages/b/bash-5.1.8-9.el9.x86_64.rpm", "repodata/repomd.xml", "repodata/ab-primary.xml.gz"},
		"arch": {"core/os/x86_64/glibc-2.39-1-x86_64.pkg.tar.zst", "core/os/x86_64/glibc-2.39-1-x86_64.pkg.tar.zst.sig", "core/os/x86_64/core.db"},
		"apk":  {"v3.20/main/x86_64/busybox-1.36.1-r29.apk", "v3.20/main/x86_64/APKINDEX.tar.gz"},
		"oci":  {"manifests/library/hello-world/latest", "manifests/library/hello-world/sha256:ab", "blobs/library/hello-world/sha256:cd"},
	}
	for format, paths := range packages {
		for _, path := range paths {
			put(format, path, http.StatusOK)
		}
	}

	r, err := st.Repo.Get(t.Context(), id)
	must(t, err)
	must(t, st.Repo.Stats(t.Context(), r))
	if want := 2 + len(packages); r.PackageCount != want {
		t.Errorf("package count %d, want %d", r.PackageCount, want)
	}

	if code, out := a.call("PATCH", "/api/v1/repos/"+id, tok, p.ID, map[string]any{
		"upstream": "http://127.0.0.2:1/"}); code != http.StatusOK {
		t.Errorf("a mirror with cached packages changes its upstream: %d %v", code, out)
	}
}

func outRepoID(out map[string]any) string { return out["repo"].(map[string]any)["id"].(string) }

// A fetch from the old upstream that ends after the upstream changed or went leaves nothing cached: the next request
// asks the new upstream, and a repository whose upstream went holds nothing that keeps it from taking another.
func TestMirrorFetchOutlivesUpstreamChange(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "outlive")
	tok := member(t, st, a, p, permission.All)

	started, release := make(chan struct{}, 4), make(chan struct{})
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
		_, _ = w.Write([]byte("STALE-FROM-OLD"))
	}))
	defer old.Close()

	var asked atomic.Int32
	fresh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte("FROM-NEW"))
	}))
	defer fresh.Close()

	gem := "/r/" + p.Name + "/gems/gems/rack-1.0.0.gem"
	for _, change := range []string{fresh.URL + "/", ""} {
		code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem",
			"visibility": "public", "upstream": old.URL + "/"})
		if code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}

		repoID := outRepoID(out)
		done := make(chan int)
		go func() {
			code, _ := send(t, srv, "GET", gem, nil, nil)
			done <- code
		}()

		<-started
		if code, out := a.call("PATCH", "/api/v1/repos/gems", tok, p.ID, map[string]any{"upstream": change}); code != http.StatusOK {
			t.Fatalf("change to %q: %d %v", change, code, out)
		}

		release <- struct{}{}
		<-done

		if e, err := st.Mirror.Entry(t.Context(), repoID, "gem", "gems/rack-1.0.0.gem"); err != nil || e != nil {
			t.Errorf("after a change to %q the old upstream's fetch is cached: %+v %v", change, e, err)
		}

		if change == "" {
			if code, out := a.call("PATCH", "/api/v1/repos/gems", tok, p.ID, map[string]any{"upstream": fresh.URL + "/"}); code != http.StatusOK {
				t.Errorf("another upstream after one went: %d %v", code, out)
			}
		}

		if code, body := send(t, srv, "GET", gem, nil, nil); code != http.StatusOK || string(body) != "FROM-NEW" {
			t.Errorf("after a change to %q: %d %s", change, code, body)
		}

		if code, out := a.call("DELETE", "/api/v1/repos/gems", tok, p.ID, nil); code != http.StatusOK && code != http.StatusNoContent {
			t.Fatalf("delete: %d %v", code, out)
		}
	}

	if asked.Load() != 2 {
		t.Errorf("the new upstream was asked %d times", asked.Load())
	}
}

// A client holding a stale copy is not held by a slow upstream: it gets the copy after a short wait, and the fetch goes
// on, so the next client gets the upstream's new answer.
func TestMirrorServesStaleWhileUpstreamSlow(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = time.Minute,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "slowup")
	tok := member(t, st, a, p, permission.All)

	var body atomic.Value
	body.Store("FIRST")
	var held atomic.Bool
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if held.Load() {
			<-release
		}

		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer upstream.Close()

	code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "gems", "type": "gem",
		"visibility": "public", "upstream": upstream.URL + "/"})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	path := "/r/" + p.Name + "/gems/versions"
	if code, got := send(t, srv, "GET", path, nil, nil); code != http.StatusOK || string(got) != "FIRST" {
		t.Fatalf("first fetch: %d %s", code, got)
	}

	e, err := st.Mirror.Entry(t.Context(), outRepoID(out), "gem", "versions")
	must(t, err)
	e.ExpiresAt = time.Now().Add(-time.Minute)
	must(t, st.Mirror.PutEntry(t.Context(), e, ""))

	held.Store(true)
	body.Store("SECOND")
	start := time.Now()
	if code, got := send(t, srv, "GET", path, nil, nil); code != http.StatusOK || string(got) != "FIRST" {
		t.Errorf("stale while the upstream is slow: %d %s", code, got)
	}

	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("the client waited %s for a slow upstream", took)
	}

	close(release)
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, got := send(t, srv, "GET", path, nil, nil)
		if code == http.StatusOK && string(got) == "SECOND" {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("the fetch that went on was not kept: %d %s", code, got)
		}

		time.Sleep(50 * time.Millisecond)
	}
}
