package mirror

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
)

// memoryCache keeps the entries of one upstream, the rest of the store is not there to call.
type memoryCache struct {
	store.MirrorStore
	entries map[string]mirrormodel.Entry
}

func (s *memoryCache) Entry(_ context.Context, _, _, path string) (*mirrormodel.Entry, error) {
	if e, ok := s.entries[path]; ok {
		return &e, nil
	}

	return nil, nil
}

func (s *memoryCache) PutEntry(_ context.Context, e *mirrormodel.Entry, _ string) error {
	s.entries[e.Path] = *e

	return nil
}

func (s *memoryCache) Touch(context.Context, string, string, string, time.Time) error { return nil }

func testMirror(t *testing.T) (*Mirror, *memoryCache, blob.Store) {
	t.Helper()
	fs, err := blob.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cfg := &env.Config{}
	cfg.Mirror.AllowPrivate = true
	cfg.Mirror.UpstreamTimeout = 5 * time.Second
	cache := &memoryCache{entries: map[string]mirrormodel.Entry{}}

	return New(&env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Store: &store.Store{Mirror: cache},
		Blob: fs}), cache, fs
}

// A cached file lost from the blob store is fetched again on the request after the one that found it gone, from an
// upstream that answers a validator with a 304 too, whether it is served or read.
func TestLostBlobIsFetchedAgain(t *testing.T) {
	m, cache, blobs := testMirror(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)

			return
		}

		_, _ = w.Write([]byte("the bytes"))
	}))
	defer upstream.Close()

	up := &mirrormodel.Upstream{RepoID: "r", Format: "apt", URL: upstream.URL}
	app := fiber.New()
	app.Get("/*", func(c fiber.Ctx) error { return m.Serve(c, up, c.Params("*"), true) })
	serve := func(path string) error {
		resp, err := app.Test(httptest.NewRequest("GET", "/"+path, nil))
		if err != nil {
			return err
		}

		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("answered %d", resp.StatusCode)
		}

		return nil
	}
	read := func(path string) error {
		_, _, err := m.Read(t.Context(), up, path, 1<<20)

		return err
	}

	for name, tc := range map[string]struct {
		path string
		get  func(string) error
	}{
		"a package served": {"pool/main/h/hello/hello_1_amd64.deb", serve},
		"an index read":    {"dists/stable/Release", read},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.get(tc.path); err != nil {
				t.Fatal(err)
			}

			if err := blobs.Delete(t.Context(), cache.entries[tc.path].BlobHash); err != nil {
				t.Fatal(err)
			}

			if err := tc.get(tc.path); err == nil {
				t.Error("a lost file was answered")
			}

			if err := tc.get(tc.path); err != nil {
				t.Errorf("the request after the loss: %v", err)
			}
		})
	}
}

// Repodata of plain names moves with the repomd.xml that lists it, that named by its checksum is asked for once.
func TestPlainRepodataIsAskedForAgain(t *testing.T) {
	m, _, _ := testMirror(t)
	generation := 1
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "generation %d", generation)
	}))
	defer upstream.Close()

	up := &mirrormodel.Upstream{RepoID: "r", Format: "rpm", URL: upstream.URL, MetadataTTL: time.Nanosecond}
	byDigest := "x86_64/repodata/" + strings.Repeat("ab", 32) + "-primary.xml.gz"
	want := map[string]string{"x86_64/repodata/repomd.xml": "generation 2", "x86_64/repodata/primary.xml.gz": "generation 2",
		byDigest: "generation 1"}
	for ; generation <= 2; generation++ {
		for path, last := range want {
			_, body, err := m.Read(t.Context(), up, path, 1<<20)
			if err != nil {
				t.Fatal(err)
			}

			if generation == 2 && string(body) != last {
				t.Errorf("%s = %s, want %s", path, body, last)
			}
		}
	}
}
