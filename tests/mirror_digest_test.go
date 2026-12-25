package tests

import (
	"crypto/sha1" //nolint:gosec // npm's shasum.
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A file kept for good is the one its index names: a broken answer of the upstream is a 502 and is asked for again,
// never kept and served from then on.
func TestMirrorChecksDigests(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	a := projectClient{t: t, srv: server.New(rt)}
	p := newProject(t, st, "digests")
	tok := member(t, st, a, p, permission.All)

	const good, bad = "THE FILE", "<html>an error page</html>"
	long, short := sha512.Sum512([]byte(good)), sha1.Sum([]byte(good))
	byHash := "/dists/trixie/main/binary-amd64/by-hash/"

	var broken atomic.Bool
	var url string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		npmDoc := func(dist string) {
			_, _ = fmt.Fprintf(w, `{"name":"kit","versions":{"1.0.0":{"dist":{%s"tarball":"%s/file"}}}}`, dist, url)
		}
		switch {
		case r.URL.Path == "/npm/integrity":
			npmDoc(`"shasum":"ignored","integrity":"sha512-` + base64.StdEncoding.EncodeToString(long[:]) + `",`)
		case r.URL.Path == "/npm/shasum":
			npmDoc(`"shasum":"` + hex.EncodeToString(short[:]) + `",`)
		case r.URL.Path == "/simple/kit/":
			w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
			_, _ = fmt.Fprintf(w, `{"files":[{"filename":"kit-1.0.0.whl","url":"%s/file","hashes":{"sha256":"%s"},"core-metadata":{"sha256":"%s"}}]}`,
				url, sha256Hex([]byte(good)), sha256Hex([]byte(good)))
		case r.URL.Path == "/file" || r.URL.Path == "/file.metadata" || strings.HasPrefix(r.URL.Path, "/apt"+byHash):
			if broken.Load() {
				_, _ = w.Write([]byte(bad))

				return
			}

			_, _ = w.Write([]byte(good))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	url = upstream.URL

	for name, body := range map[string]map[string]any{
		"js":  {"type": "npm", "upstream": url + "/npm"},
		"py":  {"type": "pypi", "upstream": url + "/simple"},
		"deb": {"upstream": url + "/apt", "upstream_format": "apt"},
	} {
		body["name"], body["visibility"] = name, "public"
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, body); code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, code, out)
		}
	}

	for name, path := range map[string]string{
		"npm by integrity": "js/integrity/-/integrity-1.0.0.tgz",
		"npm by shasum":    "js/shasum/-/shasum-1.0.0.tgz",
		"pypi file":        "py/files/kit/kit-1.0.0.whl",
		"pypi metadata":    "py/files/kit/kit-1.0.0.whl.metadata",
		"apt SHA256":       "deb/apt" + byHash + "SHA256/" + sha256Hex([]byte(good)),
		"apt SHA512":       "deb/apt" + byHash + "SHA512/" + hex.EncodeToString(long[:]),
	} {
		t.Run(name, func(t *testing.T) {
			broken.Store(true)
			if code, got := a.raw("GET", "/r/"+p.Name+"/"+path, "", "", nil); code != http.StatusBadGateway ||
				!strings.Contains(string(got), "another file than its index lists") {
				t.Errorf("another file: %d %s", code, got)
			}

			broken.Store(false)
			if code, got := a.raw("GET", "/r/"+p.Name+"/"+path, "", "", nil); code != http.StatusOK || string(got) != good {
				t.Errorf("the file once the upstream is well: %d %s", code, got)
			}

			// Kept from then on, the upstream is not asked again.
			broken.Store(true)
			if code, got := a.raw("GET", "/r/"+p.Name+"/"+path, "", "", nil); code != http.StatusOK || string(got) != good {
				t.Errorf("the file kept: %d %s", code, got)
			}
		})
	}
}
