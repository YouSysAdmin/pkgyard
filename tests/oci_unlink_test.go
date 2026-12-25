package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A blob is unlinked when no manifest of its own repository names it, and an operator sees the images that name one.
func TestUnlinkUnusedBlobs(t *testing.T) {
	db, st := dbtest.Open(t)
	a := projectClient{t: t, srv: server.New(testRuntime(st))}
	p := newProject(t, st, "blobs")
	tok := member(t, st, a, p, permission.All)
	used, unused := strings.Repeat("a", 64), strings.Repeat("b", 64)
	old := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"one", "two"} {
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": name, "type": "oci"}); code != http.StatusCreated {
			t.Fatalf("create: %d %v", code, out)
		}

		r, err := st.Repo.Find(t.Context(), p.ID, name)
		must(t, err)
		for _, digest := range []string{used, unused} {
			_, err := db.Exec(`INSERT INTO oci_blobs (repo_id, digest, size, created_at) VALUES ($1, $2, 1, $3)`, r.ID, digest, old)
			must(t, err)
		}

		// Only the first repository's manifests name the blob, those of two images.
		if name == "one" {
			for _, image := range []string{"app", "web"} {
				_, err := db.Exec(`INSERT INTO oci_manifests (repo_id, image, digest, media_type, size, blobs, created_at)
					VALUES ($1, $2, 'cc', 'x', 1, jsonb_build_array($3::text), now())`, r.ID, image, used)
				must(t, err)
			}
		}
	}

	refs, err := st.Publish.BlobRefs(t.Context(), store.BlobFilter{Hash: used}, 10)
	if err != nil || len(refs) != 2 || refs[0].Path != "app, web" || refs[1].Path != "" {
		t.Errorf("the images that name the blob: %+v %v", refs, err)
	}

	if n, err := st.OCI.UnlinkUnused(t.Context(), old); err != nil || n != 0 {
		t.Errorf("unlinked %d blobs linked since: %v", n, err)
	}

	if n, err := st.OCI.UnlinkUnused(t.Context(), time.Now().Add(-24*time.Hour)); err != nil || n != 3 {
		t.Errorf("unlinked %d blobs, want 3: %v", n, err)
	}

	var repo, digest string
	must(t, db.QueryRow(`SELECT r.name, b.digest FROM oci_blobs b JOIN repos r ON r.id = b.repo_id`).Scan(&repo, &digest))
	if repo != "one" || digest != used {
		t.Errorf("kept %s in %s", digest, repo)
	}
}
