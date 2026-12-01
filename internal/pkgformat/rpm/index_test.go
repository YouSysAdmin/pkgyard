package rpm

import (
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/pkgformattest"
)

func indexPackage(t *testing.T, arch string) pkgformat.IndexPackage {
	t.Helper()
	data, err := os.ReadFile("../testdata/hello.rpm")
	if err != nil {
		t.Fatal(err)
	}

	m, err := Format{}.Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	// Through JSON as the database carries it, numbers and lists in their generic shapes.
	raw, _ := json.Marshal(m.Fields)
	fields := map[string]any{}
	_ = json.Unmarshal(raw, &fields)

	m.Arch = arch
	tg := pkgformat.Target{Dist: "el9"}

	return pkgformat.IndexPackage{Target: tg, Name: m.Name, Version: m.Version, Arch: arch, Summary: m.Summary,
		Path: Format{}.Path(tg, m), Size: int64(len(data)), SHA256: "abc", Fields: fields}
}

func gunzip(t *testing.T, data []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	out, _ := io.ReadAll(r)

	return string(out)
}

// Every architecture gets repodata listing its packages and the noarch ones, primary.xml carries what dnf resolves
// with, and repomd.xml names each file by the digest it has.
func TestIndex(t *testing.T) {
	in := pkgformat.IndexInput{Repo: "tools", Origin: "acme", Dist: "el9", Signer: pkgformattest.Signer{},
		Now: time.Unix(1800000000, 0), Packages: []pkgformat.IndexPackage{indexPackage(t, "x86_64"), indexPackage(t, "noarch")}}

	files, err := Format{}.Index(in)
	if err != nil {
		t.Fatal(err)
	}

	byPath := map[string][]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Data
	}

	repomd := string(byPath["el9/x86_64/repodata/repomd.xml"])
	if repomd == "" || string(byPath["el9/x86_64/repodata/repomd.xml.asc"]) != "SIG" {
		t.Fatalf("no x86_64 repodata: %v", keys(byPath))
	}

	if _, ok := byPath["el9/noarch/repodata/repomd.xml"]; ok {
		t.Error("noarch got a repository of its own beside x86_64")
	}

	var primary string
	for path, data := range byPath {
		if strings.HasPrefix(path, "el9/x86_64/repodata/") && strings.HasSuffix(path, "-primary.xml.gz") {
			name := strings.TrimPrefix(path, "el9/x86_64/")
			if !strings.Contains(repomd, `href="`+name+`"`) || !strings.Contains(repomd, name[len("repodata/"):64+len("repodata/")]) {
				t.Errorf("repomd does not name %s by its digest:\n%s", name, repomd)
			}

			primary = gunzip(t, data)
		}
	}

	for _, want := range []string{
		`packages="2"`, `<name>hello-pkgyard</name>`, `<version epoch="1" ver="1.2.3~rc1" rel="2"></version>`,
		`<location href="Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm"></location>`,
		`<location href="Packages/h/hello-pkgyard-1.2.3~rc1-2.noarch.rpm"></location>`,
		`<rpm:entry name="glibc" flags="GE" epoch="0" ver="2.31"></rpm:entry>`,
		`<rpm:header-range start="360" end="1948">`, `<summary>A package for the pkgyard tests.</summary>`,
	} {
		if !strings.Contains(primary, want) {
			t.Errorf("primary.xml lacks %s", want)
		}
	}

	if strings.Contains(primary, "rpmlib(") {
		t.Error("primary.xml lists rpmlib() requirements")
	}
}

func TestSplitEVR(t *testing.T) {
	for in, want := range map[string][3]string{"2.31": {"0", "2.31", ""}, "1:2.0-3.el9": {"1", "2.0", "3.el9"}} {
		e, v, r := splitEVR(in)
		if [3]string{e, v, r} != want {
			t.Errorf("%s: %s %s %s", in, e, v, r)
		}
	}
}

func keys(m map[string][]byte) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}

	return out
}
