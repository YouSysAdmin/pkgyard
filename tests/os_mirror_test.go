package tests

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A system repository with an upstream mirrors one format of an OS distribution's repository: its paths served from
// the upstream as it signed them, the packages and the indexes by hash kept for good and fetched once, a redirect to
// a CDN followed. It takes no uploads, serves no key of its own and nothing outside its format, and keeps its
// upstream.
func TestOSMirror(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "osmirror")
	tok := member(t, st, a, p, permission.All)

	deb := []byte("a deb of hello")
	cdn := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debian/pool/main/h/hello/hello_1.0_amd64.deb" {
			_, _ = w.Write(deb)

			return
		}

		w.WriteHeader(http.StatusNotFound)
	}}
	cdnSrv := httptest.NewServer(cdn)
	defer cdnSrv.Close()

	byHash := "Package: hello\nVersion: 1.0\nArchitecture: amd64\nFilename: pool/main/h/hello/hello_1.0_amd64.deb\n" +
		"Size: 100\n\nPackage: other\nVersion: 2.0\nArchitecture: all\nFilename: pool/main/o/other/other_2.0_all.deb\n"
	upstream := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/debian/dists/bookworm/InRelease":
			_, _ = w.Write([]byte("-----BEGIN PGP SIGNED MESSAGE-----\nOrigin: Debian\nSHA256:\n" +
				" ab12 15 main/binary-amd64/Packages.xz\n"))
		case strings.HasPrefix(r.URL.Path, "/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/"):
			_, _ = w.Write([]byte(byHash))
		case r.URL.Path == "/debian/dists/bookworm/evil.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<script>alert(1)</script>"))
		case strings.HasPrefix(r.URL.Path, "/debian/pool/"):
			http.Redirect(w, r, cdnSrv.URL+r.URL.Path, http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}}
	upstreamSrv := httptest.NewServer(upstream)
	defer upstreamSrv.Close()

	if code, _ := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "debian", "upstream": upstreamSrv.URL + "/debian"}); code != http.StatusBadRequest {
		t.Errorf("a mirror without its format: %d", code)
	}

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "debian", "visibility": "public",
		"upstream": upstreamSrv.URL + "/debian", "upstream_format": "apt"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("GET", "/api/v1/repos/debian", tok, p.ID, nil)
	repo, _ := out["repo"].(map[string]any)
	up, _ := out["upstream"].(map[string]any)
	if up["url"] != upstreamSrv.URL+"/debian" || up["format"] != "apt" || fmt.Sprint(repo["formats"]) != "[apt]" ||
		repo["signing_key"] != "" {
		t.Errorf("the mirror: %v", out)
	}

	get := func(path string) (int, []byte) {
		t.Helper()
		resp, err := srv.App().Test(httptest.NewRequest("GET", "/r/"+p.Name+"/debian/"+path, nil))
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, b
	}

	for range 2 {
		if code, b := get("apt/dists/bookworm/InRelease"); code != http.StatusOK || !strings.Contains(string(b), "Origin: Debian") {
			t.Fatalf("InRelease: %d %s", code, b)
		}

		if code, b := get("apt/dists/bookworm/main/binary-amd64/by-hash/SHA256/ab12"); code != http.StatusOK || string(b) != byHash {
			t.Fatalf("an index by its hash: %d %s", code, b)
		}

		if code, b := get("apt/pool/main/h/hello/hello_1.0_amd64.deb"); code != http.StatusOK || !bytes.Equal(b, deb) {
			t.Fatalf("a package through a redirect: %d %s", code, b)
		}
	}

	if cdn.times("/debian/pool/main/h/hello/hello_1.0_amd64.deb") != 1 ||
		upstream.times("/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/ab12") != 1 ||
		upstream.times("/debian/dists/bookworm/InRelease") != 1 {
		t.Errorf("the upstream was asked %v, the CDN %v", upstream.asked, cdn.asked)
	}

	// The console's list of what the mirror keeps: searched, packages or indexes, a file dropped.
	files := func(query string) (int, []any) {
		t.Helper()
		_, out := a.call("GET", "/api/v1/repos/debian/cache?"+query, tok, p.ID, nil)
		list, _ := out["files"].([]any)

		return int(out["total"].(float64)), list
	}

	if total, list := files("q=hello&kind=packages"); total != 1 || len(list) != 1 ||
		list[0].(map[string]any)["path"] != "pool/main/h/hello/hello_1.0_amd64.deb" {
		t.Errorf("cached packages: %d %v", total, list)
	}

	// An index by its hash is an index, named as the dist's Release lists it.
	indexes := map[string]string{}
	total, list := files("kind=indexes")
	for _, f := range list {
		m := f.(map[string]any)
		name, _ := m["index"].(string)
		indexes[m["path"].(string)] = m["kind"].(string) + " " + name
	}

	if total != 2 || indexes["dists/bookworm/InRelease"] != "index " ||
		indexes["dists/bookworm/main/binary-amd64/by-hash/SHA256/ab12"] != "index Packages.xz" {
		t.Errorf("cached indexes: %d %v", total, indexes)
	}

	if total, _ := files(""); total != 3 {
		t.Errorf("every cached file: %d", total)
	}

	// What the upstream offers, read out of the Packages kept, the package fetched marked cached.
	_, offered := a.call("GET", "/api/v1/repos/debian/upstream-packages", tok, p.ID, nil)
	got := []string{}
	for _, l := range offered["packages"].([]any) {
		m := l.(map[string]any)
		got = append(got, fmt.Sprint(m["name"], " ", m["version"], " ", m["target"], " ", m["cached"]))
	}

	if want := "hello 1.0 bookworm/main/amd64 true,other 2.0 bookworm/main/amd64 false"; strings.Join(got, ",") != want {
		t.Errorf("the upstream's packages: %v, want %s", got, want)
	}

	if _, out := a.call("GET", "/api/v1/repos/debian/upstream-packages?cached=false&q=oth", tok, p.ID, nil); out["total"] != float64(1) {
		t.Errorf("the upstream's packages not cached: %v", out)
	}

	if code, _ := a.call("DELETE", "/api/v1/repos/debian/cache/file?path=dists/bookworm/InRelease", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("drop a cached file: %d", code)
	}

	if total, _ := files("kind=indexes"); total != 1 {
		t.Errorf("indexes after the drop: %d", total)
	}

	// An upstream's page is served as data, never as a page of this origin.
	resp, err := srv.App().Test(httptest.NewRequest("GET", "/r/"+p.Name+"/debian/apt/dists/bookworm/evil.html", nil))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("an upstream's html: %d %v", resp.StatusCode, resp.Header)
	}

	for _, path := range []string{"key.asc", "rpm/repodata/repomd.xml", "apt/dists/trixie/InRelease"} {
		if code, _ := get(path); code != http.StatusNotFound {
			t.Errorf("%s: %d", path, code)
		}
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, _ := send(t, srv, "POST", "/api/v1/repos/debian/packages", bytes.NewReader([]byte("x")), auth); code != http.StatusBadRequest {
		t.Errorf("an upload to a mirror: %d", code)
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/debian", tok, p.ID, map[string]any{"upstream": ""}); code != http.StatusBadRequest {
		t.Errorf("a mirror dropping its upstream: %d", code)
	}

	// What only a repository that holds uploads has is refused on a mirror, as at create.
	for _, body := range []map[string]any{{"architectures": []string{"amd64"}}, {"browse": true},
		{"keep_versions": 3}, {"sign_packages": "off"}, {"signing_key": "default"}} {
		if code, _ := a.raw("PATCH", "/api/v1/repos/debian", tok, p.ID, body); code != http.StatusBadRequest {
			t.Errorf("%v on a mirror: %d", body, code)
		}
	}

	if code, _ := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "own"}); code != http.StatusCreated {
		t.Fatal("a system repository")
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/own", tok, p.ID, map[string]any{"upstream": upstreamSrv.URL}); code != http.StatusBadRequest {
		t.Errorf("an upstream for a repository holding uploads: %d", code)
	}

	_, out = a.call("GET", "/api/v1/repos/debian/setup", tok, p.ID, nil)
	if !strings.Contains(fmt.Sprint(out), "sudo sed -i") || !strings.Contains(fmt.Sprint(out), "/r/"+p.Name+"/debian/apt") {
		t.Errorf("setup: %v", out)
	}
}
