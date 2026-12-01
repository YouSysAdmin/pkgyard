package arch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/pkgformattest"
)

func indexPackage(t *testing.T, file, version string) pkgformat.IndexPackage {
	t.Helper()
	data, err := os.ReadFile("../testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}

	m, err := Format{}.Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	if version != "" {
		m.Version = version
	}

	if err := (Format{}).SignDetached(bytes.NewReader(data), m, pkgformattest.Signer{}); err != nil {
		t.Fatal(err)
	}

	return pkgformat.IndexPackage{Name: m.Name, Version: m.Version, Arch: m.Arch, Path: Format{}.Path(pkgformat.Target{}, m),
		Size: int64(len(data)), MD5: "md5", SHA256: "sha", Fields: m.Fields}
}

func untar(t *testing.T, data []byte) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}

		if err != nil {
			t.Fatal(err)
		}

		body, _ := io.ReadAll(tr)
		out[h.Name] = string(body)
	}
}

// A database lists the newest version of each package of its architecture and the any ones, with the package's
// signature, and the files database its paths.
func TestIndex(t *testing.T) {
	in := pkgformat.IndexInput{Repo: "extra", Signer: pkgformattest.Signer{}, Now: time.Unix(1800000000, 0),
		Packages: []pkgformat.IndexPackage{
			indexPackage(t, "hello.pkg.tar.zst", ""), indexPackage(t, "hello.pkg.tar.zst", "1:1.2.4-1"),
			indexPackage(t, "hello-doc.pkg.tar.zst", ""),
		}}

	files, err := Format{}.Index(in)
	if err != nil {
		t.Fatal(err)
	}

	byPath := map[string][]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Data
	}

	for _, p := range []string{"x86_64/extra.db", "x86_64/extra.db.sig", "x86_64/extra.files", "x86_64/extra.db.tar.gz"} {
		if _, ok := byPath[p]; !ok {
			t.Fatalf("no %s in %d files", p, len(files))
		}
	}

	db := untar(t, byPath["x86_64/extra.db"])
	if _, old := db["hello-pkgyard-1:1.2.3~rc1-2/desc"]; old {
		t.Error("an older version is listed")
	}

	desc := db["hello-pkgyard-1:1.2.4-1/desc"]
	for _, want := range []string{"%NAME%\nhello-pkgyard\n\n", "%VERSION%\n1:1.2.4-1\n\n", "%DEPENDS%\nglibc>=2.31\n\n",
		"%PGPSIG%\nU0lH\n\n", "%CSIZE%\n"} {
		if !strings.Contains(desc, want) {
			t.Errorf("desc lacks %q:\n%s", want, desc)
		}
	}

	if _, ok := db["hello-pkgyard-doc-1:1.2.3~rc1-2/desc"]; !ok {
		t.Errorf("the any package is not in x86_64's database: %v", db)
	}

	files2 := untar(t, byPath["x86_64/extra.files"])
	if !strings.Contains(files2["hello-pkgyard-1:1.2.4-1/files"], "%FILES%\nusr/\n") {
		t.Errorf("files: %v", files2)
	}
}
