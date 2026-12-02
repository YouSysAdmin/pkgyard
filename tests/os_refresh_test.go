package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

func hexsum(b []byte) string {
	s := sha256.Sum256(b)

	return hex.EncodeToString(s[:])
}

// A mirror of an OS repository keeps its indexes fresh ahead of any machine: apt's InRelease fetched again and the
// Packages and translations of each target by their hash, rpm's repomd.xml and what dnf reads of it but the file
// lists, all pinned. A newer InRelease releases the index by hash it no longer names, a target the upstream lacks is
// recorded as the run's failure.
func TestOSMirrorRefresh(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "osrefresh")
	tok := member(t, st, a, p, permission.All)

	var mu sync.Mutex
	version := 1
	files := func() map[string][]byte {
		mu.Lock()
		defer mu.Unlock()

		amd := []byte(fmt.Sprintf("Package: hello\nVersion: %d\n", version))
		arm := []byte("Package: hello\nArchitecture: arm64\n")
		tr := []byte("Package: hello\nDescription-en: hi\n")
		release := fmt.Sprintf("Origin: Debian\nAcquire-By-Hash: yes\nSHA256:\n %s %d main/binary-amd64/Packages.xz\n"+
			" %s %d main/binary-arm64/Packages.xz\n %s %d main/i18n/Translation-en.bz2\n",
			hexsum(amd), len(amd), hexsum(arm), len(arm), hexsum(tr), len(tr))
		out := map[string][]byte{
			"/debian/dists/bookworm/InRelease":                                       []byte(release),
			"/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/" + hexsum(amd): amd,
			"/debian/dists/bookworm/main/binary-arm64/by-hash/SHA256/" + hexsum(arm): arm,
			"/debian/dists/bookworm/main/i18n/by-hash/SHA256/" + hexsum(tr):          tr,
		}

		return out
	}

	repomd := `<repomd><data type="primary"><location href="repodata/aa-primary.xml.gz"/></data>
<data type="filelists"><location href="repodata/bb-filelists.xml.gz"/></data>
<data type="updateinfo"><location href="repodata/cc-updateinfo.xml.gz"/></data></repomd>`
	upstream := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		if body, ok := files()[r.URL.Path]; ok {
			_, _ = w.Write(body)

			return
		}

		switch r.URL.Path {
		case "/rocky/9/BaseOS/x86_64/os/repodata/repomd.xml":
			_, _ = w.Write([]byte(repomd))
		case "/rocky/9/BaseOS/x86_64/os/repodata/aa-primary.xml.gz", "/rocky/9/BaseOS/x86_64/os/repodata/cc-updateinfo.xml.gz":
			_, _ = w.Write([]byte("data"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}}
	upstreamSrv := httptest.NewServer(upstream)
	defer upstreamSrv.Close()

	for _, m := range []map[string]any{
		{"name": "debian", "upstream": upstreamSrv.URL + "/debian", "upstream_format": "apt"},
		{"name": "rocky", "upstream": upstreamSrv.URL + "/rocky", "upstream_format": "rpm"},
	} {
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, m); code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}
	}

	if code, _ := a.call("PUT", "/api/v1/repos/debian/refresh", tok, p.ID, map[string]any{"targets": []string{"bookworm/main"}}); code != http.StatusBadRequest {
		t.Errorf("a target of two segments for apt: %d", code)
	}

	if code, out := a.call("PUT", "/api/v1/repos/debian/refresh", tok, p.ID, map[string]any{
		"targets": []string{"bookworm/main/amd64", "bookworm/main/arm64", "trixie/main/amd64"}, "every_hours": 12}); code != http.StatusOK {
		t.Fatalf("set the refresh: %d %v", code, out)
	}

	if code, _ := a.call("PUT", "/api/v1/repos/rocky/refresh", tok, p.ID, map[string]any{
		"targets": []string{"9/BaseOS/x86_64/os"}, "every_minutes": 1}); code != http.StatusOK {
		t.Fatalf("set the rpm refresh: %d", code)
	}

	refresher := mirror.NewRefresher(rt, mirror.New(rt))
	ctx := context.Background()
	if n, err := refresher.Once(ctx); err != nil || n != 2 {
		t.Fatalf("refresh: %d %v", n, err)
	}

	_, out := a.call("GET", "/api/v1/repos/debian/refresh", tok, p.ID, nil)
	f, _ := out["refresh"].(map[string]any)
	if fmt.Sprint(f["last_fetched"]) != "4" || !strings.Contains(fmt.Sprint(f["last_error"]), "trixie/main/amd64") ||
		fmt.Sprint(f["every_seconds"]) != "43200" {
		t.Errorf("the apt refresh: %v", f)
	}

	_, out = a.call("GET", "/api/v1/repos/rocky/refresh", tok, p.ID, nil)
	f, _ = out["refresh"].(map[string]any)
	if fmt.Sprint(f["last_fetched"]) != "3" || f["last_error"] != "" || fmt.Sprint(f["every_seconds"]) != "60" {
		t.Errorf("the rpm refresh: %v", f)
	}

	if upstream.times("/rocky/9/BaseOS/x86_64/os/repodata/bb-filelists.xml.gz") != 0 {
		t.Errorf("the file lists were fetched")
	}

	pinned := func(name, like string) int {
		_, out := a.call("GET", "/api/v1/repos/"+name, tok, p.ID, nil)
		repo, _ := out["repo"].(map[string]any)
		up, _ := out["upstream"].(map[string]any)
		entries, err := st.Mirror.Entries(ctx, fmt.Sprint(repo["id"]), fmt.Sprint(up["format"]), "")
		must(t, err)
		n := 0
		for _, e := range entries {
			if e.Pinned && strings.Contains(e.Path, like) {
				n++
			}
		}

		return n
	}

	oldHash := hexsum([]byte("Package: hello\nVersion: 1\n"))
	if pinned("debian", oldHash) != 1 || pinned("debian", "binary-arm64") != 1 || pinned("rocky", "repodata/") != 3 {
		t.Errorf("pinned after the first run")
	}

	// Upstream moves on: the next run fetches the new Packages by its hash and releases the old one.
	mu.Lock()
	version = 2
	mu.Unlock()
	if code, _ := a.call("POST", "/api/v1/repos/debian/refresh/run", tok, p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("run now: %d", code)
	}

	if _, err := refresher.Once(ctx); err != nil {
		t.Fatal(err)
	}

	newHash := hexsum([]byte("Package: hello\nVersion: 2\n"))
	if pinned("debian", newHash) != 1 || pinned("debian", oldHash) != 0 || pinned("debian", "binary-arm64") != 1 {
		t.Errorf("pinned after the upstream moved on")
	}

	// Other targets release what the old ones pinned.
	if code, _ := a.call("PUT", "/api/v1/repos/rocky/refresh", tok, p.ID, map[string]any{
		"targets": []string{"9/AppStream/x86_64/os"}}); code != http.StatusOK {
		t.Fatalf("change the targets: %d", code)
	}

	if n := pinned("rocky", "BaseOS"); n != 0 {
		t.Errorf("%d pins left of a target dropped", n)
	}

	if code, _ := a.call("DELETE", "/api/v1/repos/debian/refresh", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("stop refreshing: %d", code)
	}

	if pinned("debian", "") != 0 {
		t.Errorf("pins left after the refresh stopped")
	}
}
