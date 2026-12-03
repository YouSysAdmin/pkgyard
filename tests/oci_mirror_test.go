package tests

import (
	"encoding/base64"
	"encoding/json/v2"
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

// An OCI repository with an upstream mirrors a registry the way Docker Hub is reached: a 401 naming a realm, a token
// asked of it with the upstream's user and password for the image's pull scope, the blobs redirected to a CDN on
// another host. Each manifest and blob is fetched once and kept, a blob that is not its digest is refused, the tag
// list is answered under the name asked, and nothing is pushed.
func TestOCIMirror(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "ocimirror")
	tok := member(t, st, a, p, permission.All)

	config := []byte(`{"architecture":"amd64","os":"linux"}`)
	layer := []byte("a layer of hello")
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": sha(config), "size": len(config)},
		"layers": []any{map[string]any{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": sha(layer), "size": len(layer)}}})
	forged := sha([]byte("what the CDN should have sent"))

	cdn := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + sha(config):
			_, _ = w.Write(config)
		case "/" + sha(layer):
			_, _ = w.Write(layer)
		case "/" + forged:
			_, _ = w.Write([]byte("something else"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}}
	cdnSrv := httptest.NewServer(cdn)
	defer cdnSrv.Close()

	var realm *httptest.Server
	auth := &counted{asked: map[string]int{}}
	auth.serve = func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		if user != "mirror" || pass != "s3cret" || r.URL.Query().Get("scope") != "repository:team/hello:pull" ||
			r.URL.Query().Get("service") != "fake" {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		_, _ = w.Write([]byte(`{"token":"granted","expires_in":300}`))
	}
	realm = httptest.NewServer(auth)
	defer realm.Close()

	registry := &counted{asked: map[string]int{}}
	registry.serve = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer granted" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="fake",scope="repository:team/hello:pull"`, realm.URL+"/token"))
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		switch {
		case r.URL.Path == "/v2/team/hello/manifests/1.0" || r.URL.Path == "/v2/team/hello/manifests/"+sha(manifest):
			if !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.manifest.v1+json") {
				t.Errorf("a manifest asked for as %q", r.Header.Get("Accept"))
			}

			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", sha(manifest))
			_, _ = w.Write(manifest)
		case strings.HasPrefix(r.URL.Path, "/v2/team/hello/blobs/"):
			http.Redirect(w, r, cdnSrv.URL+"/"+strings.TrimPrefix(r.URL.Path, "/v2/team/hello/blobs/"), http.StatusTemporaryRedirect)
		case r.URL.Path == "/v2/team/hello/tags/list":
			_, _ = w.Write([]byte(`{"name":"team/hello","tags":["1.0","2.0"]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
	registrySrv := httptest.NewServer(registry)
	defer registrySrv.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "hub", "type": "oci", "visibility": "public",
		"upstream": registrySrv.URL + "/v2/", "upstream_username": "mirror", "upstream_password": "s3cret"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("GET", "/api/v1/repos/hub", tok, p.ID, nil)
	upstream, _ := out["upstream"].(map[string]any)
	if upstream["url"] != registrySrv.URL || upstream["username"] != "mirror" || upstream["has_password"] != true ||
		strings.Contains(fmt.Sprint(out), "s3cret") {
		t.Errorf("the upstream as answered: %v", upstream)
	}

	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writer, _ := out["secret"].(string)

	call := func(method, path string, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := srv.App().Test(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		b, _ := io.ReadAll(resp.Body)

		return resp.StatusCode, resp.Header, b
	}

	name := "/v2/" + p.Name + "/hub/team/hello"
	for range 2 {
		code, hdr, _ := call("HEAD", name+"/manifests/1.0", nil)
		if code != http.StatusOK || hdr.Get("Docker-Content-Digest") != sha(manifest) ||
			hdr.Get("Content-Type") != "application/vnd.oci.image.manifest.v1+json" || hdr.Get("Content-Length") != fmt.Sprint(len(manifest)) {
			t.Fatalf("head the manifest: %d %v", code, hdr)
		}

		if code, _, got := call("GET", name+"/manifests/"+sha(manifest), nil); code != http.StatusOK || string(got) != string(manifest) {
			t.Fatalf("the manifest by digest: %d %s", code, got)
		}

		for _, b := range [][]byte{config, layer} {
			if code, hdr, got := call("GET", name+"/blobs/"+sha(b), nil); code != http.StatusOK || string(got) != string(b) ||
				hdr.Get("Docker-Content-Digest") != sha(b) {
				t.Fatalf("a blob: %d %s", code, got)
			}
		}
	}

	// Each was fetched once, a token asked for once, the blobs from the CDN.
	if n := registry.times("/v2/team/hello/manifests/1.0"); n != 2 {
		t.Errorf("the tag was asked for %d times, once refused and once with the token", n)
	}

	// The manifest fetched by its tag is served by its digest from the cache, as containerd asks for it next.
	if n := registry.times("/v2/team/hello/manifests/" + sha(manifest)); n != 0 {
		t.Errorf("the manifest by digest was asked of the upstream %d times", n)
	}

	if n := auth.times("/token"); n != 1 {
		t.Errorf("a token was asked for %d times", n)
	}

	if cdn.times("/"+sha(layer)) != 1 || cdn.times("/"+sha(config)) != 1 {
		t.Errorf("the CDN was asked %v", cdn.asked)
	}

	// The console lists what the mirror holds: the image, its tag, what pulling it fetches, when it was last pulled.
	code, out := a.call("GET", "/api/v1/repos/hub/images", tok, p.ID, nil)
	images, _ := out["images"].([]any)
	if code != http.StatusOK || out["cached"] != true || len(images) != 1 {
		t.Fatalf("cached images: %d %v", code, out)
	}

	img, _ := images[0].(map[string]any)
	tags, _ := img["tags"].([]any)
	tag, _ := tags[0].(map[string]any)
	want := fmt.Sprint(len(manifest) + len(config) + len(layer))
	if img["image"] != "team/hello" || len(tags) != 1 || tag["tag"] != "1.0" || tag["digest"] != sha(manifest) ||
		fmt.Sprint(tag["size"]) != want || tag["last_used_at"] == nil || fmt.Sprint(img["manifests"]) != "1" {
		t.Errorf("the cached image: %v", img)
	}

	// A tag forgotten is asked of the upstream again at the next pull, the blobs stay.
	if code, _ := a.call("DELETE", "/api/v1/repos/hub/images/tag?image=team/hello&tag=1.0", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("forget the tag: %d", code)
	}

	before := registry.times("/v2/team/hello/manifests/1.0")
	if code, _, _ := call("HEAD", name+"/manifests/1.0", nil); code != http.StatusOK || registry.times("/v2/team/hello/manifests/1.0") != before+1 {
		t.Errorf("the tag after it was forgotten: %d", code)
	}

	if code, _, _ := call("GET", name+"/blobs/"+sha(layer), nil); code != http.StatusOK || cdn.times("/"+sha(layer)) != 1 {
		t.Errorf("the layer was fetched again after the tag was forgotten: %d", code)
	}

	if code, _, _ := call("GET", name+"/blobs/"+forged, nil); code != http.StatusBadGateway {
		t.Errorf("a blob that is not its digest: %d", code)
	}

	// Nothing is cached of it, the upstream is asked again rather than the bad answer kept for good.
	if code, _, _ := call("GET", name+"/blobs/"+forged, nil); code != http.StatusBadGateway || cdn.times("/"+forged) != 2 {
		t.Errorf("a blob that is not its digest, asked again: %d, fetched %d times", code, cdn.times("/"+forged))
	}

	if code, _, got := call("GET", name+"/tags/list", nil); code != http.StatusOK ||
		string(got) != `{"name":"`+p.Name+`/hub/team/hello","tags":["1.0","2.0"]}` {
		t.Errorf("tags: %d %s", code, got)
	}

	if code, _, _ := call("GET", name+"/manifests/9.9", nil); code != http.StatusNotFound {
		t.Errorf("a tag the upstream lacks: %d", code)
	}

	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("token:"+writer))
	if code, _, _ := call("POST", name+"/blobs/uploads/", map[string]string{"Authorization": basic}); code != http.StatusMethodNotAllowed {
		t.Errorf("a push to a mirror: %d", code)
	}

	// A wrong password: the realm refuses, the mirror answers 502 for what it does not hold.
	if code, _ := a.call("PATCH", "/api/v1/repos/hub", tok, p.ID, map[string]any{"upstream_password": "wrong"}); code != http.StatusOK {
		t.Fatalf("set the password: %d", code)
	}

	if code, _, _ := call("GET", name+"/manifests/2.0", nil); code != http.StatusBadGateway {
		t.Errorf("a tag with a wrong password: %d", code)
	}

	// The image removed from the cache, then the whole cache cleared.
	if code, _ := a.call("DELETE", "/api/v1/repos/hub/images/image?image=team/hello", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("remove the image from the cache: %d", code)
	}

	if _, out := a.call("GET", "/api/v1/repos/hub/images", tok, p.ID, nil); len(out["images"].([]any)) != 0 {
		t.Errorf("images after the image was removed: %v", out)
	}

	if code, out := a.call("DELETE", "/api/v1/repos/hub/cache", tok, p.ID, nil); code != http.StatusOK {
		t.Errorf("clear the cache: %d %v", code, out)
	}

	// Another host gets no credentials meant for the one before: they go unless they are given again.
	if code, _ := a.call("PATCH", "/api/v1/repos/hub", tok, p.ID, map[string]any{"upstream": "https://elsewhere.example"}); code != http.StatusOK {
		t.Fatalf("another upstream: %d", code)
	}

	_, out = a.call("GET", "/api/v1/repos/hub", tok, p.ID, nil)
	if up, _ := out["upstream"].(map[string]any); up["username"] != "" || up["has_password"] != false {
		t.Errorf("credentials kept for another host: %v", up)
	}

}
