package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

func sha(b []byte) string {
	s := sha256.Sum256(b)

	return "sha256:" + hex.EncodeToString(s[:])
}

// An OCI repository is a registry under /v2/<project>/<repository>/<image>: blobs pushed whole or in chunks,
// mounted from another repository the caller reads, manifests and an index by tag and by digest, tags listed,
// referrers by subject. A private one answers nothing without a token, a read token pulls and never pushes.
func TestOCIRegistry(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "oci")
	tok := member(t, st, a, p, permission.All)

	for _, body := range []map[string]any{
		{"name": "images", "type": "oci"},
		{"name": "base", "type": "oci", "visibility": "public"},
	} {
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, body); code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}
	}

	_, out := a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writer, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "cleanup", "permission": "delete"})
	deleter, _ := out["secret"].(string)
	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "machines", "permission": "read"})
	reader, _ := out["secret"].(string)
	basic := func(token string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte("token:"+token))
	}

	call := func(method, path, auth string, body []byte, headers map[string]string) (int, http.Header, []byte) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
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

	// The version check asks for credentials, and takes a token.
	if code, hdr, _ := call("GET", "/v2/", "", nil, nil); code != http.StatusUnauthorized ||
		!strings.HasPrefix(hdr.Get("WWW-Authenticate"), `Bearer realm="`) || !strings.Contains(hdr.Get("WWW-Authenticate"), `/v2/token"`) ||
		hdr.Get("Docker-Distribution-API-Version") != "registry/2.0" {
		t.Fatalf("ping without a token: %d %v", code, hdr)
	}

	// The realm answers the access token back as the bearer, an anonymous one without credentials, 401 to a wrong one.
	if code, _, body := call("GET", "/v2/token?service=pkgyard&scope=repository:x:pull", basic(reader), nil, nil); code != http.StatusOK ||
		!strings.Contains(string(body), `"token":"`+reader+`"`) {
		t.Errorf("a token with credentials: %d %s", code, body)
	}

	if code, _, body := call("GET", "/v2/token", "", nil, nil); code != http.StatusOK || !strings.Contains(string(body), `"token":"pkgyard-anonymous"`) {
		t.Errorf("a token without credentials: %d %s", code, body)
	}

	if code, _, _ := call("GET", "/v2/token", basic("pkgyard_at_wrong"), nil, nil); code != http.StatusUnauthorized {
		t.Errorf("a token with a wrong credential: %d", code)
	}

	if code, _, _ := call("GET", "/v2/", "Bearer "+reader, nil, nil); code != http.StatusOK {
		t.Errorf("ping with the bearer: %d", code)
	}

	if code, _, _ := call("GET", "/v2/", basic(reader), nil, nil); code != http.StatusOK {
		t.Fatalf("ping with a token: %d", code)
	}

	if code, _, _ := call("GET", "/v2/", basic("pkgyard_at_wrong"), nil, nil); code != http.StatusUnauthorized {
		t.Errorf("ping with a wrong token: %d", code)
	}

	name := "/v2/" + p.Name + "/images/team/app"
	config := []byte(`{"architecture":"amd64","os":"linux","rootfs":{"type":"layers","diff_ids":[]}}`)
	layer := bytes.Repeat([]byte("layer bytes "), 1000)

	// A read token never pushes, no token is asked for one.
	if code, hdr, _ := call("POST", name+"/blobs/uploads/", "", nil, nil); code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") == "" {
		t.Errorf("an upload without a token: %d", code)
	}

	if code, _, _ := call("POST", name+"/blobs/uploads/", basic(reader), nil, nil); code != http.StatusForbidden {
		t.Errorf("an upload with a read token: %d", code)
	}

	// The config whole, with its digest.
	if code, hdr, body := call("POST", name+"/blobs/uploads/?digest="+sha(config), basic(writer), config, nil); code != http.StatusCreated ||
		hdr.Get("Docker-Content-Digest") != sha(config) {
		t.Fatalf("a blob whole: %d %s", code, body)
	}

	if code, _, _ := call("POST", name+"/blobs/uploads/?digest="+sha([]byte("other")), basic(writer), config, nil); code != http.StatusBadRequest {
		t.Errorf("a blob not its digest: %d", code)
	}

	// The layer in three chunks, the second sent at the wrong offset first.
	code, hdr, _ := call("POST", name+"/blobs/uploads/", basic(writer), nil, nil)
	loc := hdr.Get("Location")
	if code != http.StatusAccepted || !strings.HasPrefix(loc, name+"/blobs/uploads/") || hdr.Get("Range") != "0-0" {
		t.Fatalf("start an upload: %d %v", code, hdr)
	}

	if code, hdr, _ := call("PATCH", loc, basic(writer), layer[:5000], map[string]string{"Content-Range": "0-4999"}); code != http.StatusAccepted ||
		hdr.Get("Range") != "0-4999" {
		t.Fatalf("the first chunk: %d %v", code, hdr)
	}

	if code, _, _ := call("PATCH", loc, basic(writer), layer[5000:8000], map[string]string{"Content-Range": "100-3099"}); code != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("a chunk at the wrong offset: %d", code)
	}

	if code, _, _ := call("PATCH", loc, basic(writer), layer[5000:8000], nil); code != http.StatusAccepted {
		t.Fatalf("the second chunk: %d", code)
	}

	// A wrong digest keeps the upload, finished again with the right one.
	if code, _, _ := call("PUT", loc+"?digest="+sha(config), basic(writer), layer[8000:], nil); code != http.StatusBadRequest {
		t.Fatalf("finish with a wrong digest: %d", code)
	}

	if code, hdr, body := call("PUT", loc+"?digest="+sha(layer), basic(writer), nil, nil); code != http.StatusCreated ||
		hdr.Get("Docker-Content-Digest") != sha(layer) {
		t.Fatalf("finish the upload: %d %s", code, body)
	}

	if code, hdr, _ := call("HEAD", name+"/blobs/"+sha(layer), basic(reader), nil, nil); code != http.StatusOK ||
		hdr.Get("Content-Length") != fmt.Sprint(len(layer)) {
		t.Errorf("head the layer: %d %v", code, hdr)
	}

	if code, _, got := call("GET", name+"/blobs/"+sha(layer), basic(reader), nil, map[string]string{"Range": "bytes=12-23"}); code != http.StatusPartialContent ||
		string(got) != "layer bytes " {
		t.Errorf("a range of the layer: %d %q", code, got)
	}

	descriptor := func(mediaType string, b []byte) map[string]any {
		return map[string]any{"mediaType": mediaType, "digest": sha(b), "size": len(b)}
	}
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config": descriptor("application/vnd.oci.image.config.v1+json", config),
		"layers": []any{descriptor("application/vnd.oci.image.layer.v1.tar+gzip", layer)}})
	ctype := map[string]string{"Content-Type": "application/vnd.oci.image.manifest.v1+json"}

	// A manifest naming a blob the repository lacks is refused.
	missing, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"config": descriptor("application/vnd.oci.image.config.v1+json", []byte("nothing")), "layers": []any{}})
	if code, _, body := call("PUT", name+"/manifests/broken", basic(writer), missing, ctype); code != http.StatusBadRequest ||
		!strings.Contains(string(body), "MANIFEST_BLOB_UNKNOWN") {
		t.Errorf("a manifest of a missing blob: %d %s", code, body)
	}

	if code, hdr, body := call("PUT", name+"/manifests/1.0", basic(writer), manifest, ctype); code != http.StatusCreated ||
		hdr.Get("Docker-Content-Digest") != sha(manifest) {
		t.Fatalf("push the manifest: %d %s", code, body)
	}

	// Images pushed are never hidden behind an upstream, a mirror is a repository of its own.
	if code, _ := a.call("PATCH", "/api/v1/repos/images", tok, p.ID, map[string]any{"upstream": "https://ghcr.io"}); code != http.StatusBadRequest {
		t.Errorf("an upstream for a repository holding images: %d", code)
	}

	auth := map[string]string{"Authorization": "Bearer " + tok, server.ProjectHeader: p.ID}
	if code, _ := send(t, srv, "POST", "/api/v1/repos/images/packages", bytes.NewReader([]byte("x")), auth); code != http.StatusBadRequest {
		t.Errorf("a package upload to an OCI repository: %d", code)
	}

	code, hdr, got := call("GET", name+"/manifests/1.0", basic(reader), nil, nil)
	if code != http.StatusOK || !bytes.Equal(got, manifest) || hdr.Get("Content-Type") != "application/vnd.oci.image.manifest.v1+json" ||
		hdr.Get("Docker-Content-Digest") != sha(manifest) {
		t.Fatalf("pull the manifest by tag: %d %v", code, hdr)
	}

	if code, _, got := call("GET", name+"/manifests/"+sha(manifest), basic(reader), nil, nil); code != http.StatusOK || !bytes.Equal(got, manifest) {
		t.Errorf("pull the manifest by digest: %d", code)
	}

	// An index of it, tagged latest, and a signature referring to it.
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json",
		"manifests": []any{map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": sha(manifest),
			"size": len(manifest), "platform": map[string]any{"os": "linux", "architecture": "amd64"}}}})
	if code, _, body := call("PUT", name+"/manifests/latest", basic(writer), index,
		map[string]string{"Content-Type": "application/vnd.oci.image.index.v1+json"}); code != http.StatusCreated {
		t.Fatalf("push the index: %d %s", code, body)
	}

	empty := []byte("{}")
	if code, _, _ := call("POST", name+"/blobs/uploads/?digest="+sha(empty), basic(writer), empty, nil); code != http.StatusCreated {
		t.Fatal("the empty config")
	}

	signature, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"artifactType": "application/vnd.dev.cosign.artifact.sig.v1+json",
		"config":       descriptor("application/vnd.oci.empty.v1+json", empty), "layers": []any{},
		"subject": descriptor("application/vnd.oci.image.manifest.v1+json", manifest)})
	if code, hdr, body := call("PUT", name+"/manifests/"+sha(signature), basic(writer), signature, ctype); code != http.StatusCreated ||
		hdr.Get("OCI-Subject") != sha(manifest) {
		t.Fatalf("push a signature: %d %s", code, body)
	}

	code, _, got = call("GET", name+"/referrers/"+sha(manifest), basic(reader), nil, nil)
	if code != http.StatusOK || !strings.Contains(string(got), sha(signature)) || !strings.Contains(string(got), "cosign") {
		t.Errorf("referrers: %d %s", code, got)
	}

	if code, _, got := call("GET", name+"/tags/list", basic(reader), nil, nil); code != http.StatusOK ||
		string(got) != `{"name":"`+p.Name+`/images/team/app","tags":["1.0","latest"]}` {
		t.Errorf("tags: %d %s", code, got)
	}

	if code, hdr, got := call("GET", name+"/tags/list?n=1", basic(reader), nil, nil); code != http.StatusOK ||
		!strings.Contains(string(got), `["1.0"]`) || !strings.Contains(hdr.Get("Link"), "last=1.0") {
		t.Errorf("a page of tags: %d %s %v", code, got, hdr)
	}

	// Private: nothing without a token, a token of the project reads.
	if code, _, _ := call("GET", name+"/manifests/1.0", "", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("a private manifest without a token: %d", code)
	}

	if code, _, _ := call("GET", "/v2/"+p.Name+"/nothing/app/manifests/1.0", "", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("an unknown repository without a token: %d", code)
	}

	if code, _, _ := call("GET", "/v2/"+p.Name+"/nothing/app/manifests/1.0", basic(reader), nil, nil); code != http.StatusNotFound {
		t.Errorf("an unknown repository with a token: %d", code)
	}

	// A blob of another repository is read through it alone, mounted when the caller reads it there.
	other := "/v2/" + p.Name + "/base/app"
	if code, _, _ := call("HEAD", other+"/blobs/"+sha(layer), "", nil, nil); code != http.StatusNotFound {
		t.Errorf("a blob of another repository: %d", code)
	}

	if code, _, _ := call("POST", other+"/blobs/uploads/?mount="+sha(layer)+"&from="+p.Name+"/images/team/app", basic(writer), nil, nil); code != http.StatusCreated {
		t.Errorf("mount the layer: %d", code)
	}

	if code, _, _ := call("HEAD", other+"/blobs/"+sha(layer), "Bearer pkgyard-anonymous", nil, nil); code != http.StatusOK {
		t.Errorf("the mounted layer, public, with the anonymous bearer: %d", code)
	}

	if code, _, _ := call("HEAD", name+"/blobs/"+sha(layer), "Bearer pkgyard-anonymous", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("a private layer with the anonymous bearer: %d", code)
	}

	// The console's list: the image, its tags newest first, what each pulls, the index's platforms.
	code, out = a.call("GET", "/api/v1/repos/images/images", tok, p.ID, nil)
	images, _ := out["images"].([]any)
	if code != http.StatusOK || len(images) != 1 {
		t.Fatalf("images: %d %v", code, out)
	}

	img, _ := images[0].(map[string]any)
	tags, _ := img["tags"].([]any)
	latest, _ := tags[0].(map[string]any)
	if img["image"] != "team/app" || !strings.HasSuffix(fmt.Sprint(img["reference"]), "/"+p.Name+"/images/team/app") ||
		len(tags) != 2 || latest["tag"] != "latest" || fmt.Sprint(latest["platforms"]) != "[linux/amd64]" ||
		fmt.Sprint(latest["size"]) != fmt.Sprint(len(index)+len(manifest)+len(config)+len(layer)) || fmt.Sprint(img["manifests"]) != "3" {
		t.Errorf("the image: %v", img)
	}

	if code, _ := a.call("DELETE", "/api/v1/repos/images/images/tag?image=team/app&tag=nothing", tok, p.ID, nil); code != http.StatusNotFound {
		t.Errorf("delete a tag that is not there: %d", code)
	}

	// A tag removed leaves the manifest, a manifest removed takes its tags. A write token deletes nothing.
	if code, _, _ := call("DELETE", name+"/manifests/latest", basic(writer), nil, nil); code != http.StatusForbidden {
		t.Errorf("delete a tag with a write token: %d", code)
	}

	if code, _, _ := call("DELETE", name+"/manifests/latest", basic(deleter), nil, nil); code != http.StatusAccepted {
		t.Errorf("delete a tag: %d", code)
	}

	if code, _, _ := call("DELETE", name+"/manifests/"+sha(manifest), basic(deleter), nil, nil); code != http.StatusAccepted {
		t.Errorf("delete a manifest: %d", code)
	}

	if code, _, got := call("GET", name+"/tags/list", basic(reader), nil, nil); code != http.StatusOK || string(got) != `{"name":"`+p.Name+`/images/team/app","tags":[]}` {
		t.Errorf("tags after the deletes: %d %s", code, got)
	}

	if code, _ := a.call("DELETE", "/api/v1/repos/images/images/image?image=team/app", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("delete the image: %d", code)
	}

	if _, out := a.call("GET", "/api/v1/repos/images/images", tok, p.ID, nil); len(out["images"].([]any)) != 0 {
		t.Errorf("images after the image was deleted: %v", out)
	}

	if code, out := a.call("GET", "/api/v1/repos/images/setup", tok, p.ID, nil); code != http.StatusOK ||
		!strings.Contains(fmt.Sprint(out), "docker login") || !strings.Contains(fmt.Sprint(out), "/"+p.Name+"/images/<name>") {
		t.Errorf("setup: %d %v", code, out)
	}
}
