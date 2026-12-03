package tests

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A sync rule of an OCI mirror fetches ahead what it names: a glob's newest tags by a version sort, each tag's
// manifest, the platforms chosen of an index, every blob, all pinned so eviction keeps them until the rule goes. A
// rule the upstream cannot answer records why.
func TestOCISync(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.DownloadTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second,
		time.Minute, true
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	p := newProject(t, st, "ocisync")
	tok := member(t, st, a, p, permission.All)

	// The upstream: team/app with tags 1.8, 1.9, 1.10 and 2.0, 1.10 an index of amd64, arm64 and s390x images.
	paths := map[string][]byte{}
	ctypes := map[string]string{}
	// Each image is built once: a map's keys come out in any order, so another build may be another digest.
	built := map[string][]byte{}
	image := func(arch string) []byte {
		if m, ok := built[arch]; ok {
			return m
		}

		config := []byte(`{"architecture":"` + arch + `","os":"linux"}`)
		layer := []byte("layer of " + arch)
		paths["/v2/team/app/blobs/"+sha(config)] = config
		paths["/v2/team/app/blobs/"+sha(layer)] = layer
		m, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
			"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": sha(config), "size": len(config)},
			"layers": []any{map[string]any{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": sha(layer), "size": len(layer)}}})
		paths["/v2/team/app/manifests/"+sha(m)] = m
		ctypes["/v2/team/app/manifests/"+sha(m)] = "application/vnd.oci.image.manifest.v1+json"
		built[arch] = m

		return m
	}

	var children []any
	for _, arch := range []string{"amd64", "arm64", "s390x"} {
		m := image(arch)
		children = append(children, map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest": sha(m), "size": len(m), "platform": map[string]any{"os": "linux", "architecture": arch}})
	}

	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json",
		"manifests": children})
	paths["/v2/team/app/manifests/1.10"] = index
	ctypes["/v2/team/app/manifests/1.10"] = "application/vnd.oci.image.index.v1+json"
	for _, tag := range []string{"1.8", "1.9", "2.0"} {
		paths["/v2/team/app/manifests/"+tag] = image("amd64")
		ctypes["/v2/team/app/manifests/"+tag] = "application/vnd.oci.image.manifest.v1+json"
	}

	paths["/v2/team/app/tags/list"] = []byte(`{"name":"team/app","tags":["1.8","1.9","1.10","2.0"]}`)
	registry := &counted{asked: map[string]int{}, serve: func(w http.ResponseWriter, r *http.Request) {
		body, ok := paths[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		if ct := ctypes[r.URL.Path]; ct != "" {
			w.Header().Set("Content-Type", ct)
		}

		_, _ = w.Write(body)
	}}
	registrySrv := httptest.NewServer(registry)
	defer registrySrv.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "hub", "type": "oci",
		"upstream": registrySrv.URL}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	code, out := a.call("POST", "/api/v1/repos/hub/sync", tok, p.ID, map[string]any{"image": "team/app", "tags": "1.*", "keep": 2})
	if code != http.StatusCreated {
		t.Fatalf("a sync rule: %d %v", code, out)
	}

	rule, _ := out["rule"].(map[string]any)
	if code, _ := a.call("POST", "/api/v1/repos/hub/sync", tok, p.ID, map[string]any{"image": "team/app", "tags": "9.9"}); code != http.StatusCreated {
		t.Fatalf("a rule of a missing tag: %d", code)
	}

	syncer := oci.NewSyncer(rt, mirror.New(rt))
	ctx := context.Background()
	if n, err := syncer.Once(ctx); err != nil || n != 2 {
		t.Fatalf("sync: %d %v", n, err)
	}

	_, out = a.call("GET", "/api/v1/repos/hub/sync", tok, p.ID, nil)
	rules, _ := out["rules"].([]any)
	byTags := map[string]map[string]any{}
	for _, r := range rules {
		m, _ := r.(map[string]any)
		byTags[fmt.Sprint(m["tags"])] = m
	}

	if fmt.Sprint(byTags["1.*"]["last_fetched"]) != "[1.10 1.9]" || byTags["1.*"]["last_error"] != "" ||
		byTags["1.*"]["last_run_at"] == nil {
		t.Errorf("the glob rule after a run: %v", byTags["1.*"])
	}

	if !strings.Contains(fmt.Sprint(byTags["9.9"]["last_error"]), "team/app:9.9") {
		t.Errorf("the rule of a missing tag: %v", byTags["9.9"])
	}

	// The platforms chosen alone: amd64 and arm64 of the index, never s390x.
	if registry.times("/v2/team/app/blobs/"+sha([]byte("layer of s390x"))) != 0 ||
		registry.times("/v2/team/app/blobs/"+sha([]byte("layer of arm64"))) != 1 ||
		registry.times("/v2/team/app/manifests/1.8") != 0 || registry.times("/v2/team/app/manifests/2.0") != 0 {
		t.Errorf("the upstream was asked %v", registry.asked)
	}

	_, out = a.call("GET", "/api/v1/repos/hub", tok, p.ID, nil)
	repo, _ := out["repo"].(map[string]any)
	cached := func() (pinned, all int) {
		entries, err := st.Mirror.Entries(ctx, fmt.Sprint(repo["id"]), "oci", "")
		must(t, err)
		for _, e := range entries {
			all++
			if e.Pinned {
				pinned++
			}
		}

		return pinned, all
	}

	// 1.10's index by its tag and its digest, two manifests and their four blobs, 1.9's manifest, by its digest that
	// of 1.10's amd64 image, its blobs that image's, and the tag list unpinned.
	if pinned, all := cached(); pinned != 9 || all != 10 {
		t.Errorf("cached %d, %d pinned", all, pinned)
	}

	if _, err := st.Mirror.Evict(ctx, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}

	if pinned, all := cached(); pinned != 9 || all != 9 {
		t.Errorf("after eviction cached %d, %d pinned", all, pinned)
	}

	// The cached images say which tags a rule keeps.
	_, out = a.call("GET", "/api/v1/repos/hub/images", tok, p.ID, nil)
	if !strings.Contains(fmt.Sprint(out), "pinned:true") {
		t.Errorf("the cached images do not mark the pinned tags: %v", out)
	}

	// A rule changed: one tag of the glob now, every platform, and the run after it fetches s390x too.
	code, out = a.call("PATCH", "/api/v1/repos/hub/sync/"+fmt.Sprint(rule["id"]), tok, p.ID,
		map[string]any{"keep": 1, "platforms": []string{"all"}, "every_hours": 12})
	changed, _ := out["rule"].(map[string]any)
	if code != http.StatusOK || fmt.Sprint(changed["keep"]) != "1" || fmt.Sprint(changed["platforms"]) != "[all]" ||
		fmt.Sprint(changed["every_seconds"]) != "43200" || changed["image"] != "team/app" {
		t.Fatalf("change the rule: %d %v", code, out)
	}

	if code, _ := a.call("PATCH", "/api/v1/repos/hub/sync/"+fmt.Sprint(rule["id"]), tok, p.ID,
		map[string]any{"tags": "9.9"}); code != http.StatusConflict {
		t.Errorf("a rule changed into another's: %d", code)
	}

	if _, err := syncer.Once(ctx); err != nil {
		t.Fatal(err)
	}

	if registry.times("/v2/team/app/blobs/"+sha([]byte("layer of s390x"))) != 1 {
		t.Errorf("the changed rule did not fetch s390x: %v", registry.asked)
	}

	if code, _ := a.call("POST", "/api/v1/repos/hub/sync/"+fmt.Sprint(rule["id"])+"/run", tok, p.ID, nil); code != http.StatusNoContent {
		t.Errorf("run now: %d", code)
	}

	for _, r := range rules {
		m, _ := r.(map[string]any)
		if code, _ := a.call("DELETE", "/api/v1/repos/hub/sync/"+fmt.Sprint(m["id"]), tok, p.ID, nil); code != http.StatusNoContent {
			t.Errorf("delete a rule: %d", code)
		}
	}

	if _, err := st.Mirror.Evict(ctx, time.Now().Add(time.Hour), 0); err != nil {
		t.Fatal(err)
	}

	if pinned, all := cached(); pinned != 0 || all != 0 {
		t.Errorf("after the rules went, cached %d, %d pinned", all, pinned)
	}

	if code, _ := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "own", "type": "oci"}); code != http.StatusCreated {
		t.Fatal("an OCI repository")
	}

	if code, _ := a.call("POST", "/api/v1/repos/own/sync", tok, p.ID, map[string]any{"image": "x", "tags": "1"}); code != http.StatusBadRequest {
		t.Errorf("a sync rule of a repository without an upstream: %d", code)
	}
}
