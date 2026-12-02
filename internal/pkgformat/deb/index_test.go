package deb

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/pkgformattest"
)

func indexPackage(t *testing.T, arch, component string) pkgformat.IndexPackage {
	t.Helper()
	data, err := os.ReadFile("../testdata/hello.deb")
	if err != nil {
		t.Fatal(err)
	}

	m, err := Format{}.Parse(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	m.Arch = arch
	tg := pkgformat.Target{Dist: "bookworm", Component: component}

	return pkgformat.IndexPackage{Target: tg, Name: m.Name, Version: m.Version, Arch: arch, Path: Format{}.Path(tg, m),
		Size: 766, MD5: "m", SHA1: "s1", SHA256: "s256", SHA512: "s512", Fields: m.Fields}
}

// A suite lists every component and architecture, an all package in every architecture's Packages, and a
// Release whose digests are those of the files it names.
func TestIndex(t *testing.T) {
	in := pkgformat.IndexInput{Repo: "stable", Origin: "acme", Dist: "bookworm", Signer: pkgformattest.Signer{},
		Now: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC),
		Packages: []pkgformat.IndexPackage{
			indexPackage(t, "amd64", "main"), indexPackage(t, "arm64", "main"), indexPackage(t, "all", "contrib"),
		}}

	files, err := Format{}.Index(in)
	if err != nil {
		t.Fatal(err)
	}

	byPath := map[string][]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Data
	}

	release := string(byPath["dists/bookworm/Release"])
	for _, want := range []string{"Suite: bookworm\n", "Architectures: amd64 arm64\n", "Components: contrib main\n",
		"Date: Mon, 23 Nov 2026 10:00:00 UTC\n", "SHA256:\n"} {
		if !strings.Contains(release, want) {
			t.Errorf("Release lacks %q:\n%s", want, release)
		}
	}

	for _, p := range []string{"main/binary-amd64/Packages", "main/binary-arm64/Packages.gz", "contrib/binary-amd64/Packages.xz"} {
		data, ok := byPath["dists/bookworm/"+p]
		sum := sha256.Sum256(data)
		if !ok || !strings.Contains(release, " "+hex.EncodeToString(sum[:])+" ") {
			t.Errorf("%s missing or not in the Release", p)
		}

		// The same bytes by their digests, beside the file.
		parent, _, _ := strings.CutLast(p, "/")
		dir := "dists/bookworm/" + parent + "/by-hash/"
		sum512 := sha512.Sum512(data)
		for _, h := range []string{"SHA256/" + hex.EncodeToString(sum[:]), "SHA512/" + hex.EncodeToString(sum512[:])} {
			if got, ok := byPath[dir+h]; !ok || !bytes.Equal(got, data) {
				t.Errorf("%s is not served at %s", p, dir+h)
			}
		}
	}

	if !strings.Contains(release, "Acquire-By-Hash: yes\n") {
		t.Errorf("the Release does not say by-hash:\n%s", release)
	}

	amd := string(byPath["dists/bookworm/main/binary-amd64/Packages"])
	if strings.Count(amd, "Package: ") != 1 || !strings.Contains(amd, "Architecture: amd64\n") ||
		!strings.Contains(amd, "Filename: pool/main/h/hello-pkgyard/hello-pkgyard_1.2.3~rc1-2_amd64.deb\nSize: 766\n") {
		t.Errorf("amd64 Packages:\n%s", amd)
	}

	if all := string(byPath["dists/bookworm/contrib/binary-arm64/Packages"]); !strings.Contains(all, "Package: hello-pkgyard") {
		t.Errorf("an all package is not in arm64's Packages:\n%s", all)
	}

	if !bytes.HasPrefix(byPath["dists/bookworm/InRelease"], []byte("CLEAR\nOrigin: acme")) || string(byPath["dists/bookworm/Release.gpg"]) != "SIG" {
		t.Error("signatures")
	}
}

func TestWithoutFields(t *testing.T) {
	got := withoutFields("Package: x\nSize: 9\nDescription: a\n more\nFilename: y\n continued\nVersion: 1", dropped)
	if got != "Package: x\nDescription: a\n more\nVersion: 1\n" {
		t.Errorf("got %q", got)
	}
}

// A package name starts with a letter or a digit, so it never escapes its directory.
func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"hello": true, "0ad": true, "g++": true, "libc6.1": true, "..": false,
		".hidden": false, "-x": false, "+x": false, "a": false, "Hello": false, "a/b": false} {
		if got := validName(name); got != want {
			t.Errorf("validName(%q) = %v, want %v", name, got, want)
		}
	}
}
