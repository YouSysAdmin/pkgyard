package tests

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// Retention keeps each image's newest tags and the protected ones, then deletes the manifests nothing names once
// they are a day old: a child of an index kept stays, so does a manifest pushed by digest within the day.
func TestOCIRetention(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "ociretain")
	tok := member(t, st, a, p, permission.All)

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "images", "type": "oci",
		"keep_versions": 2, "protected_tags": []string{"latest", "release-*", "latest"}}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	_, out := a.call("GET", "/api/v1/repos/images", tok, p.ID, nil)
	repo, _ := out["repo"].(map[string]any)
	if fmt.Sprint(repo["protected_tags"]) != "[latest release-*]" || fmt.Sprint(repo["keep_versions"]) != "2" {
		t.Errorf("the repository: %v", repo)
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/images", tok, p.ID, map[string]any{"protected_tags": []string{"a b"}}); code != http.StatusBadRequest {
		t.Errorf("a protected tag with a space: %d", code)
	}

	_, out = a.call("POST", "/api/v1/tokens", tok, p.ID, map[string]any{"name": "ci", "permission": "write"})
	writer, _ := out["secret"].(string)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("token:"+writer))
	name := "/v2/" + p.Name + "/images/app"
	send := func(method, path string, body []byte, ctype string) int {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Authorization", auth)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}

		resp, err := srv.App().Test(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()

		_, _ = io.Copy(io.Discard, resp.Body)

		return resp.StatusCode
	}

	// Each push an image of its own config, the tags pushed a moment apart so their order is plain.
	push := func(ref, label string) []byte {
		t.Helper()
		config := []byte(`{"label":"` + label + `"}`)
		if code := send("POST", name+"/blobs/uploads/?digest="+sha(config), config, ""); code != http.StatusCreated {
			t.Fatalf("the config of %s: %d", label, code)
		}

		m, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
			"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": sha(config), "size": len(config)},
			"layers": []any{}})
		ref = cmp.Or(ref, sha(m))

		if code := send("PUT", name+"/manifests/"+ref, m, "application/vnd.oci.image.manifest.v1+json"); code != http.StatusCreated {
			t.Fatalf("the manifest of %s: %d", label, code)
		}

		time.Sleep(20 * time.Millisecond)

		return m
	}

	v1 := push("v1", "one")
	v2 := push("v2", "two")
	child := push("", "child")
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json",
		"manifests": []any{map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": sha(child),
			"size": len(child), "platform": map[string]any{"os": "linux", "architecture": "amd64"}}}})
	if code := send("PUT", name+"/manifests/multi", index, "application/vnd.oci.image.index.v1+json"); code != http.StatusCreated {
		t.Fatalf("the index: %d", code)
	}

	time.Sleep(20 * time.Millisecond)
	push("v3", "three")
	push("latest", "newest")
	push("release-1", "release")

	state := func() (tags []string, manifests []string) {
		ctx := context.Background()
		_, out := a.call("GET", "/api/v1/repos/images", tok, p.ID, nil)
		repo, _ := out["repo"].(map[string]any)
		list, err := st.OCI.TagList(ctx, fmt.Sprint(repo["id"]), nil)
		must(t, err)
		for _, tg := range list {
			tags = append(tags, tg.Tag)
		}

		ms, err := st.OCI.Manifests(ctx, fmt.Sprint(repo["id"]))
		must(t, err)
		for _, m := range ms {
			manifests = append(manifests, "sha256:"+m.Digest)
		}

		slices.Sort(tags)

		return tags, manifests
	}

	// Within the day the tags past the newest two go, their manifests stay.
	if _, err := oci.Retain(context.Background(), rt, time.Now()); err != nil {
		t.Fatal(err)
	}

	tags, manifests := state()
	if fmt.Sprint(tags) != "[latest multi release-1 v3]" || len(manifests) != 7 {
		t.Errorf("after retention: tags %v, %d manifests", tags, len(manifests))
	}

	// A day later the manifests of v1 and v2 go, the index's child stays.
	if _, err := oci.Retain(context.Background(), rt, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	_, manifests = state()
	if len(manifests) != 5 || slices.Contains(manifests, sha(v1)) || slices.Contains(manifests, sha(v2)) ||
		!slices.Contains(manifests, sha(child)) {
		t.Errorf("after a day: %v", manifests)
	}

	// What retention read may be older than the push it races: a tag pushed again or a manifest tagged since the
	// read is kept, never deleted from the old view.
	ctx := context.Background()
	_, out = a.call("GET", "/api/v1/repos/images", tok, p.ID, nil)
	repoID := fmt.Sprint(out["repo"].(map[string]any)["id"])
	old := push("", "old")
	read, err := st.OCI.TagList(ctx, repoID, nil)
	must(t, err)
	push("v3", "three again")
	for _, tg := range read {
		if tg.Tag == "v3" {
			if gone, err := st.OCI.PruneTag(ctx, repoID, tg); err != nil || gone {
				t.Errorf("a tag pushed again since it was read was deleted: %v", err)
			}
		}
	}

	if code := send("PUT", name+"/manifests/stable", old, "application/vnd.oci.image.manifest.v1+json"); code != http.StatusCreated {
		t.Fatalf("tag the old manifest: %d", code)
	}

	digest := sha(old)[len("sha256:"):]
	if gone, err := st.OCI.PruneManifest(ctx, repoID, "app", digest, time.Now().Add(48*time.Hour)); err != nil || gone {
		t.Errorf("a manifest tagged since it was read was deleted: %v", err)
	}

	if gone, err := st.OCI.PruneManifest(ctx, repoID, "app", sha(child)[len("sha256:"):], time.Now().Add(48*time.Hour)); err != nil || gone {
		t.Errorf("an index's child was deleted: %v", err)
	}
}
