package mirror

import (
	"archive/tar"
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadPackages(t *testing.T) {
	list, err := readPackages(strings.NewReader("Package: hello\nVersion: 2.10-3\nArchitecture: amd64\n" +
		"Description: hi\n there\nFilename: pool/main/h/hello/hello_2.10-3_amd64.deb\nSize: 53000\n\n" +
		"Package: nofile\nVersion: 1\n\nPackage: tail\nVersion: 1:2\nArchitecture: all\nFilename: pool/t.deb"))
	if err != nil || len(list) != 2 || list[0] != (Listed{Name: "hello", Version: "2.10-3", Arch: "amd64",
		Path: "pool/main/h/hello/hello_2.10-3_amd64.deb", Size: 53000}) || list[1].Version != "1:2" {
		t.Errorf("readPackages = %+v %v", list, err)
	}
}

func TestReadPrimary(t *testing.T) {
	repomd := `<repomd><data type="filelists"><location href="repodata/f.xml.gz"/></data>` +
		`<data type="primary"><location href="repodata/abc-primary.xml.gz"/></data></repomd>`
	if got := primaryOf([]byte(repomd)); got != "repodata/abc-primary.xml.gz" {
		t.Errorf("primaryOf = %q", got)
	}

	list, err := readPrimary(strings.NewReader(`<metadata><package type="rpm"><name>bash</name><arch>x86_64</arch>` +
		`<version epoch="0" ver="5.1.8" rel="9.el9"/><size package="1700000"/>` +
		`<location href="Packages/b/bash-5.1.8-9.el9.x86_64.rpm"/></package>` +
		`<package type="rpm"><name>e</name><arch>noarch</arch><version epoch="2" ver="1" rel="1"/>` +
		`<location href="Packages/e.rpm"/></package></metadata>`))
	if err != nil || len(list) != 2 || list[0] != (Listed{Name: "bash", Version: "5.1.8-9.el9", Arch: "x86_64",
		Path: "Packages/b/bash-5.1.8-9.el9.x86_64.rpm", Size: 1700000}) || list[1].Version != "2:1-1" {
		t.Errorf("readPrimary = %+v %v", list, err)
	}
}

func tarOf(t *testing.T, files map[string]string, end bool) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}

		_, _ = tw.Write([]byte(body))
	}

	if end {
		_ = tw.Close()
	} else {
		_ = tw.Flush()
	}

	return b.Bytes()
}

func TestReadPacmanDB(t *testing.T) {
	db := tarOf(t, map[string]string{"glibc-2.39-1/desc": "%FILENAME%\nglibc-2.39-1-x86_64.pkg.tar.zst\n\n" +
		"%NAME%\nglibc\n\n%VERSION%\n2.39-1\n\n%CSIZE%\n10000\n\n%ARCH%\nx86_64\n"}, true)
	list, err := readPacmanDB(bytes.NewReader(db))
	if err != nil || len(list) != 1 || list[0] != (Listed{Name: "glibc", Version: "2.39-1", Arch: "x86_64",
		Path: "glibc-2.39-1-x86_64.pkg.tar.zst", Size: 10000}) {
		t.Errorf("readPacmanDB = %+v %v", list, err)
	}
}

func TestReadAPKIndex(t *testing.T) {
	// The signature segment has no end blocks, the index follows it.
	index := append(tarOf(t, map[string]string{".SIGN.RSA.k.rsa.pub": "sig"}, false),
		tarOf(t, map[string]string{"APKINDEX": "C:x\nP:busybox\nV:1.36.1-r29\nA:x86_64\nS:500000\n\nP:tini\nV:0.19.0-r3\nA:x86_64\n"}, true)...)
	list, err := readAPKIndex(bytes.NewReader(index))
	if err != nil || len(list) != 2 || list[0] != (Listed{Name: "busybox", Version: "1.36.1-r29", Arch: "x86_64",
		Path: "busybox-1.36.1-r29.apk", Size: 500000}) || list[1].Path != "tini-0.19.0-r3.apk" {
		t.Errorf("readAPKIndex = %+v %v", list, err)
	}
}

// A small index of minimal paragraphs expands into many packages: past listingMaxEntries it lists nothing.
func TestReadPackagesBounded(t *testing.T) {
	one := "Package: q\nFilename: z\n\n"
	if _, err := readPackages(strings.NewReader(strings.Repeat(one, listingMaxEntries))); err != nil {
		t.Errorf("an index at the bound: %v", err)
	}

	if list, err := readPackages(strings.NewReader(strings.Repeat(one, listingMaxEntries+1))); !errors.Is(err,
		errTooManyListed) || list != nil {
		t.Errorf("an index past the bound = %d %v", len(list), err)
	}
}
