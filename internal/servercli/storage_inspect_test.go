package servercli

import (
	"bytes"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// check finds a blob named but not stored, one stored with another size, and one nothing names, which names and
// du read the rows behind them.
func TestStorageInspect(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	fs, err := blob.NewFS(t.TempDir())
	must(err)

	rt := &env.Runtime{Config: &env.Config{}, Log: slog.New(slog.DiscardHandler), Store: st, Blob: fs}
	rt.Config.Retention.BlobGrace = time.Hour

	p := &projectmodel.Project{ID: ids.New(), Name: "inspect-" + ids.New()[28:]}
	must(st.Project.Put(ctx, p))
	repo := func(name string) *repomodel.Repo {
		r := &repomodel.Repo{ID: ids.New(), ProjectID: p.ID, Name: name, Type: repomodel.System,
			Visibility: repomodel.Public, SignPackages: repomodel.SignAll}
		must(st.Repo.Create(ctx, r, ""))

		return r
	}

	a, b := repo("a"), repo("b")
	put := func(data string) string {
		h, _, err := fs.Put(ctx, strings.NewReader(data))
		must(err)

		return h
	}

	shared := put("shared by a and b")
	damaged := put("stored whole")
	orphan := put("named by nothing")
	missing := blob.Hash([]byte("never stored " + p.ID))
	old := time.Now().Add(-2 * time.Hour)
	must(os.Chtimes(fs.Locate(orphan), old, old))

	pkg := func(r *repomodel.Repo, name, hash string, size int64) {
		must(st.Package.Create(ctx, &repomodel.Package{ID: ids.New(), RepoID: r.ID, Format: "apt", Dist: "stable",
			Component: "main", Name: name, Version: "1", Arch: "amd64", Path: "pool/" + name + ".deb", BlobHash: hash,
			Size: size}, ""))
	}

	pkg(a, "shared", shared, int64(len("shared by a and b")))
	pkg(b, "shared", shared, int64(len("shared by a and b")))
	pkg(a, "damaged", damaged, 999)
	pkg(a, "missing", missing, 10)

	res, err := checkBlobs(ctx, rt, time.Now().Add(-time.Hour))
	must(err)

	if res.stored != 3 || res.orphans != 1 || res.oldOrphans != 1 || res.orphanBytes != int64(len("named by nothing")) {
		t.Errorf("check = %+v", res)
	}

	if !slices.Contains(res.missing, missing) || slices.Contains(res.missing, shared) {
		t.Errorf("missing = %v, want %s among them", res.missing, missing)
	}

	if len(res.damaged) != 1 || res.damaged[0].hash != damaged || res.damaged[0].want != "999" {
		t.Errorf("damaged = %+v", res.damaged)
	}

	var out bytes.Buffer
	must(which(ctx, &out, rt, shared[:10]))
	for _, want := range []string{fs.Locate(shared), p.Name + "/a", p.Name + "/b", "pool/shared.deb (stable)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("which lacks %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	must(which(ctx, &out, rt, orphan))
	if !strings.Contains(out.String(), "by nothing") {
		t.Errorf("which of an orphan:\n%s", out.String())
	}

	out.Reset()
	must(which(ctx, &out, rt, missing))
	if !strings.Contains(out.String(), "missing from") {
		t.Errorf("which of a missing blob:\n%s", out.String())
	}

	refs, err := st.Publish.BlobRefs(ctx, store.BlobFilter{Project: p.Name, Repo: "a"}, 100)
	must(err)

	if len(refs) != 3 {
		t.Errorf("ls a = %+v", refs)
	}

	per, total, err := st.Publish.BlobUsage(ctx, store.BlobFilter{Project: p.Name})
	must(err)

	sharedSize := int64(len("shared by a and b"))
	if len(per) != 2 || per[0].Repo != "a" || per[0].Blobs != 3 || per[0].Bytes != sharedSize+999+10 ||
		per[1].Blobs != 1 || per[1].Bytes != sharedSize {
		t.Errorf("du per repository = %+v", per)
	}

	if total.Blobs != 3 || total.Bytes != sharedSize+999+10 {
		t.Errorf("du total = %+v", total)
	}
}

func TestHashArg(t *testing.T) {
	h := blob.Hash([]byte("x"))
	for in, want := range map[string]string{
		h:                                        h,
		"sha256:" + h:                            h,
		"s3://bucket/pkgyard/" + h[:2] + "/" + h: h,
		"/data/blobs/" + h[:2] + "/" + h:         h,
		strings.ToUpper(h[:8]):                   h[:8],
		"abc":                                    "",
		"not-a-hash-at-all":                      "",
	} {
		got, err := hashArg(in)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("hashArg(%q) = %q %v, want %q", in, got, err, want)
		}
	}
}
