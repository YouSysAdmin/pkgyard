package tests

import (
	"net/http"
	"slices"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// A repository's statistics are the same read alone and in a list, a lookup leaves them out, and the API answers
// them however the repository was looked up.
func TestRepoStats(t *testing.T) {
	db, st := dbtest.Open(t)
	a := projectClient{t: t, srv: server.New(testRuntime(st))}
	p := newProject(t, st, "stats")
	tok := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "stable"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	r, err := st.Repo.Find(t.Context(), p.ID, "stable")
	must(t, err)
	// Two packages of one file, counted twice and its size once, and one of another format.
	for _, k := range []struct{ format, dist, hash string }{{"apt", "bookworm", "aa"}, {"apt", "trixie", "aa"}, {"rpm", "el9", "bb"}} {
		_, err := db.Exec(`
			INSERT INTO packages (id, repo_id, format, dist, name, version, arch, path, blob_hash, size, md5, sha1, sha512, created_at)
			VALUES (gen_random_uuid(), $1, $2, $3, 'hello', '1', 'amd64', $3, $4, 100, '', '', '', now())`,
			r.ID, k.format, k.dist, k.hash)
		must(t, err)
	}

	if r, err = st.Repo.ByPath(t.Context(), p.Name, "stable"); err != nil || r.PackageCount != 0 || r.Formats != nil {
		t.Errorf("a lookup read the statistics: %+v %v", r, err)
	}

	must(t, st.Repo.Stats(t.Context(), r))
	list, err := st.Repo.List(t.Context(), p.ID)
	must(t, err)
	for _, got := range append(list, r) {
		if !slices.Equal(got.Formats, []string{"apt", "rpm"}) || got.PackageCount != 3 || got.Size != 200 {
			t.Errorf("statistics = %v %d %d", got.Formats, got.PackageCount, got.Size)
		}
	}

	for _, method := range []string{"GET", "PATCH"} {
		_, out := a.call(method, "/api/v1/repos/stable", tok, p.ID, map[string]any{"description": "x"})
		if got, _ := out["repo"].(map[string]any); got["package_count"] != 3.0 || got["size"] != 200.0 {
			t.Errorf("%s answers %v", method, out)
		}
	}

	count, err := st.Repo.CountByType(t.Context())
	if err != nil || count["system"] != 1 {
		t.Errorf("by type = %v %v", count, err)
	}
}
