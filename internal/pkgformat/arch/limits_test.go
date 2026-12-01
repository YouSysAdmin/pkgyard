package arch

import (
	"archive/tar"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// A path longer than any a file system takes is refused, not kept: its bytes would be held for every entry.
func TestParseRefusesLongPath(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name, body string) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Format: tar.FormatPAX}); err != nil {
			t.Fatal(err)
		}

		_, _ = tw.Write([]byte(body))
	}

	add(".PKGINFO", "pkgname = hello\npkgver = 1.0-1\narch = x86_64\n")
	add(".MTREE", "")
	add("usr/"+strings.Repeat("a", maxPath+1), "")
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := (Format{}).Parse(&buf); !errors.Is(err, pkgformat.ErrNotPackage) {
		t.Errorf("a %d byte path: %v", maxPath+1, err)
	}
}
