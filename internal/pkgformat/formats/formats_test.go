package formats

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/apk"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/arch"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/deb"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/rpm"
)

// The fixtures come from scripts/pkgformat-fixtures.sh, nfpm building one package for every format.
func parse(t *testing.T, format, file string) *pkgformat.Meta {
	t.Helper()
	f, ok := Get(format)
	if !ok {
		t.Fatalf("no format %s", format)
	}

	data, err := os.ReadFile("../testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}

	m, err := f.Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}

	return m
}

func TestDeb(t *testing.T) {
	m := parse(t, deb.Name, "hello.deb")
	if m.Name != "hello-pkgyard" || m.Version != "1:1.2.3~rc1-2" || m.Arch != "amd64" ||
		m.Summary != "A package for the pkgyard tests." {
		t.Fatalf("meta = %+v", m)
	}

	control, _ := m.Fields[deb.FieldControl].(string)
	if !strings.HasPrefix(control, "Package: hello-pkgyard\n") || !strings.Contains(control, "Depends: libc6 (>= 2.31)") {
		t.Errorf("control = %q", control)
	}

	tg, err := deb.Format{}.Target("bookworm", "")
	if err != nil || tg.Component != "main" {
		t.Fatalf("target = %+v %v", tg, err)
	}

	if p := (deb.Format{}).Path(tg, m); p != "pool/main/h/hello-pkgyard/hello-pkgyard_1.2.3~rc1-2_amd64.deb" {
		t.Errorf("path = %s", p)
	}
}

func TestRPM(t *testing.T) {
	m := parse(t, rpm.Name, "hello.rpm")
	if m.Name != "hello-pkgyard" || m.Version != "1:1.2.3~rc1-2" || m.Arch != "x86_64" {
		t.Fatalf("meta = %+v", m)
	}

	// The byte range of the main header, as python reads it from the same file.
	if m.Fields["header_start"] != int64(360) || m.Fields["header_end"] != int64(1948) {
		t.Errorf("header range = %v %v", m.Fields["header_start"], m.Fields["header_end"])
	}

	reqs, _ := m.Fields["requires"].([]rpm.Dep)
	if !slices.ContainsFunc(reqs, func(d rpm.Dep) bool { return d.Name == "glibc" && d.Version == "2.31" && d.Flags&12 == 12 }) {
		t.Errorf("requires = %+v", reqs)
	}

	files, _ := m.Fields["files"].([]rpm.File)
	if !slices.Contains(files, rpm.File{Path: "/usr/share/hello/README"}) ||
		!slices.Contains(files, rpm.File{Path: "/usr/share/hello/empty", Type: "dir"}) {
		t.Errorf("files = %+v", files)
	}

	tg, _ := rpm.Format{}.Target("el9", "")
	if p := (rpm.Format{}).Path(tg, m); p != "el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm" {
		t.Errorf("path = %s", p)
	}

	if a := (rpm.Format{}).Alias("el9/aarch64/Packages/h/x-1-1.noarch.rpm"); a != "el9/noarch/Packages/h/x-1-1.noarch.rpm" {
		t.Errorf("alias = %q", a)
	}
}

func TestArch(t *testing.T) {
	m := parse(t, arch.Name, "hello.pkg.tar.zst")
	if m.Name != "hello-pkgyard" || m.Version != "1:1.2.3~rc1-2" || m.Arch != "x86_64" {
		t.Fatalf("meta = %+v", m)
	}

	info, _ := m.Fields[arch.FieldInfo].(map[string][]string)
	if !slices.Contains(info["depend"], "glibc>=2.31") {
		t.Errorf("pkginfo = %v", info)
	}

	files, _ := m.Fields[arch.FieldFiles].([]string)
	if !slices.Contains(files, "usr/share/hello/README") || !slices.Contains(files, "usr/share/hello/empty/") {
		t.Errorf("files = %v", files)
	}

	if p := (arch.Format{}).Path(pkgformat.Target{}, m); p != "x86_64/hello-pkgyard-1:1.2.3~rc1-2-x86_64.pkg.tar.zst" {
		t.Errorf("path = %s", p)
	}

	if a := (arch.Format{}).Alias("aarch64/x-1-1-any.pkg.tar.zst"); a != "any/x-1-1-any.pkg.tar.zst" {
		t.Errorf("alias = %q", a)
	}
}

func TestAPK(t *testing.T) {
	// The control segment is the same in both, signed or not, and python hashes it to this.
	const control = "Q1Vhq5FVZdLiuN8s3SplhpeRzCwOU="
	for _, file := range []string{"hello.apk", "hello-signed.apk"} {
		m := parse(t, apk.Name, file)
		if m.Name != "hello-pkgyard" || m.Arch != "x86_64" || !strings.HasPrefix(m.Version, "1.2.3") {
			t.Fatalf("%s: meta = %+v", file, m)
		}

		if m.Fields[apk.FieldChecksum] != control {
			t.Errorf("%s: checksum = %v", file, m.Fields[apk.FieldChecksum])
		}
	}

	tg, _ := apk.Format{}.Target("v3.20", "")
	m := &pkgformat.Meta{Name: "nginx", Version: "1.24.0-r0", Arch: "x86_64"}
	if p := (apk.Format{}).Path(tg, m); p != "v3.20/main/x86_64/nginx-1.24.0-r0.apk" {
		t.Errorf("path = %s", p)
	}
}

// A package of every architecture is kept under its format's word for one and served from each architecture's
// directory where the format has them.
func TestAnyArch(t *testing.T) {
	for _, c := range []struct{ format, file, arch, path, served string }{
		{deb.Name, "hello-doc.deb", "all", "pool/main/h/hello-pkgyard-doc/hello-pkgyard-doc_1.2.3~rc1-2_all.deb", ""},
		{rpm.Name, "hello-doc.rpm", "noarch", "el9/noarch/Packages/h/hello-pkgyard-doc-1.2.3~rc1-2.noarch.rpm",
			"el9/x86_64/Packages/h/hello-pkgyard-doc-1.2.3~rc1-2.noarch.rpm"},
		{arch.Name, "hello-doc.pkg.tar.zst", "any", "any/hello-pkgyard-doc-1:1.2.3~rc1-2-any.pkg.tar.zst",
			"x86_64/hello-pkgyard-doc-1:1.2.3~rc1-2-any.pkg.tar.zst"},
		{apk.Name, "hello-doc.apk", "noarch", "v3.20/main/noarch/hello-pkgyard-doc-1.2.3~rc1-r2.apk",
			"v3.20/main/x86_64/hello-pkgyard-doc-1.2.3~rc1-r2.apk"},
	} {
		m := parse(t, c.format, c.file)
		f, _ := Get(c.format)
		dist := map[string]string{deb.Name: "bookworm", rpm.Name: "el9", apk.Name: "v3.20"}[c.format]
		tg, _ := f.Target(dist, "")
		if m.Arch != c.arch || f.Path(tg, m) != c.path {
			t.Errorf("%s: %s at %s", c.format, m.Arch, f.Path(tg, m))
		}

		if c.served != "" && f.Alias(c.served) != c.path {
			t.Errorf("%s: %s is served from %q", c.format, c.served, f.Alias(c.served))
		}
	}
}

// A file of one format is no package of another, and an empty or cut short file is none of any.
func TestWrongFormatIsRefused(t *testing.T) {
	files := map[string]string{deb.Name: "hello.deb", rpm.Name: "hello.rpm", arch.Name: "hello.pkg.tar.zst", apk.Name: "hello.apk"}
	for format := range files {
		f, _ := Get(format)
		for other, file := range files {
			if other == format {
				continue
			}

			data, _ := os.ReadFile("../testdata/" + file)
			if _, err := f.Parse(bytes.NewReader(data)); !errors.Is(err, pkgformat.ErrNotPackage) {
				t.Errorf("%s took %s: %v", format, file, err)
			}

			if _, err := f.Parse(bytes.NewReader(data[:len(data)/3])); !errors.Is(err, pkgformat.ErrNotPackage) {
				t.Errorf("%s took a third of %s: %v", format, file, err)
			}
		}

		if _, err := f.Parse(bytes.NewReader(nil)); !errors.Is(err, pkgformat.ErrNotPackage) {
			t.Errorf("%s took nothing: %v", format, err)
		}
	}
}

func TestTargets(t *testing.T) {
	for _, c := range []struct {
		format, dist, component string
		ok                      bool
	}{
		{deb.Name, "", "", false},
		{deb.Name, "bookworm", "non-free", true},
		{deb.Name, "../etc", "", false},
		{rpm.Name, "el9", "main", false},
		{arch.Name, "", "", true},
		{arch.Name, "x", "", false},
		{apk.Name, "edge", "community", true},
	} {
		f, _ := Get(c.format)
		if _, err := f.Target(c.dist, c.component); (err == nil) != c.ok {
			t.Errorf("%s %q %q: %v", c.format, c.dist, c.component, err)
		}
	}
}

// Every fixture is told by its bytes alone, as its own format.
func TestDetect(t *testing.T) {
	for file, want := range map[string]string{
		"hello.deb": deb.Name, "hello-doc.deb": deb.Name, "hello.rpm": rpm.Name, "hello-arm.rpm": rpm.Name,
		"hello.pkg.tar.zst": arch.Name, "hello-doc.pkg.tar.zst": arch.Name, "hello.apk": apk.Name,
		"hello-signed.apk": apk.Name,
	} {
		data, err := os.ReadFile("../testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}

		f, m, err := Detect(func() io.Reader { return bytes.NewReader(data) })
		if err != nil || f.Name() != want || m.Name == "" {
			t.Errorf("%s: %v %v", file, f, err)
		}
	}

	if _, _, err := Detect(func() io.Reader { return strings.NewReader("not a package") }); !errors.Is(err, pkgformat.ErrNotPackage) {
		t.Errorf("text = %v", err)
	}
}
