package formats

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/pkgformattest"
)

// A repository holding an arm64 package and one of every architecture still has an amd64 index, listing the second.
func TestIndexForEveryArch(t *testing.T) {
	cases := map[string]string{"apt": ".deb", "rpm": ".rpm", "arch": ".pkg.tar.zst", "apk": ".apk"}
	for name, ext := range cases {
		t.Run(name, func(t *testing.T) {
			f, _ := Get(name)
			tg, err := f.Target(map[string]string{"apt": "bookworm", "rpm": "el9", "apk": "v3.20"}[name], "")
			if err != nil {
				t.Fatal(err)
			}

			amd64, arm64 := f.ArchFor("amd64"), f.ArchFor("arm64")
			in := pkgformat.IndexInput{Repo: "multi", Origin: "acme", Dist: tg.Dist, Arches: []string{amd64, arm64},
				Signer: pkgformattest.Signer{}}
			for _, file := range []string{"hello-arm" + ext, "hello-doc" + ext} {
				m := parse(t, name, file)
				p := pkgformat.IndexPackage{Target: tg, Name: m.Name, Version: m.Version, Arch: m.Arch,
					Summary: m.Summary, Path: f.Path(tg, m), Fields: m.Fields}
				in.Packages = append(in.Packages, p)
			}

			files, err := f.Index(in)
			if err != nil {
				t.Fatal(err)
			}

			if !listed(files, amd64, "hello-pkgyard-doc") || listed(files, amd64, "hello-pkgyard-arm") {
				t.Errorf("the %s index does not list the any-arch package alone", amd64)
			}

			if !listed(files, arm64, "hello-pkgyard-doc") || !listed(files, arm64, "hello-pkgyard-arm") {
				t.Errorf("the %s index lacks a package", arm64)
			}
		})
	}
}

// listed reports whether an index file of arch names pkg, read as it is or through gzip.
func listed(files []pkgformat.File, arch, pkg string) bool {
	for _, f := range files {
		p := "/" + f.Path
		if !strings.Contains(p, "/"+arch+"/") && !strings.Contains(p, "/binary-"+arch+"/") {
			continue
		}

		data := f.Data
		if zr, err := gzip.NewReader(bytes.NewReader(data)); err == nil {
			if plain, err := io.ReadAll(zr); err == nil {
				data = plain
			}
		}

		if bytes.Contains(data, []byte(pkg)) {
			return true
		}
	}

	return false
}
