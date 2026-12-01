package apk

import (
	"bufio"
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

// An APKINDEX is a signature segment naming the key, then the index segment, and lists every package with its
// control checksum, a noarch one in each architecture's.
func TestIndex(t *testing.T) {
	var pkgs []pkgformat.IndexPackage
	for _, f := range []string{"hello.apk", "hello-doc.apk"} {
		data, err := os.ReadFile("../testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}

		m, err := Format{}.Parse(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}

		tg := pkgformat.Target{Dist: "v3.20", Component: "main"}
		pkgs = append(pkgs, pkgformat.IndexPackage{Target: tg, Name: m.Name, Version: m.Version, Arch: m.Arch,
			Path: Format{}.Path(tg, m), Size: int64(len(data)), Fields: m.Fields})
	}

	files, err := Format{}.Index(pkgformat.IndexInput{Repo: "alp", Origin: "acme", Dist: "v3.20", Packages: pkgs,
		Signer: pkgformattest.Signer{}, Now: time.Unix(1800000000, 0)})
	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 1 || files[0].Path != "v3.20/main/x86_64/APKINDEX.tar.gz" {
		t.Fatalf("files: %v", files)
	}

	segments := gunzipSegments(t, files[0].Data)
	if len(segments) != 2 || !strings.Contains(segments[0], ".SIGN.RSA.test.rsa.pub") || !strings.Contains(segments[0], "RSASIG") {
		t.Fatalf("signature segment: %q", segments)
	}

	// The signature segment has no end of archive, so the two read as one tar.
	if strings.Count(segments[0], "\x00") > 1024 {
		t.Error("the signature segment ends its tar")
	}

	for _, want := range []string{"C:Q1Vhq5FVZdLiuN8s3SplhpeRzCwOU=\nP:hello-pkgyard\nV:1.2.3~rc1-r2\nA:x86_64\n",
		"P:hello-pkgyard-doc\n", "A:noarch\n", "D:musl>=1.2\n"} {
		if !strings.Contains(segments[1], want) {
			t.Errorf("APKINDEX lacks %q", want)
		}
	}
}

func gunzipSegments(t *testing.T, data []byte) []string {
	t.Helper()
	br := bufio.NewReader(bytes.NewReader(data))
	var out []string
	for {
		if _, err := br.Peek(1); errors.Is(err, io.EOF) {
			return out
		}

		z, err := gzip.NewReader(br)
		if err != nil {
			t.Fatal(err)
		}

		z.Multistream(false)
		body, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}

		out = append(out, string(body))
	}
}
