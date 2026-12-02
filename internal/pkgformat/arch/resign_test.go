package arch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"
)

func TestWithoutSignatures(t *testing.T) {
	desc := "%FILENAME%\nhello-1-1-any.pkg.tar.zst\n\n%NAME%\nhello\n\n%PGPSIG%\nU0lH\n\n%CSIZE%\n10\n"
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "hello-1-1/", Typeflag: tar.TypeDir, Mode: 0o755})
	_ = tw.WriteHeader(&tar.Header{Name: "hello-1-1/desc", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(desc))})
	_, _ = tw.Write([]byte(desc))
	_ = tw.Close()
	_ = gz.Close()

	out, err := WithoutSignatures(raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	r, err := gzip.NewReader(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}

	tr := tar.NewReader(r)
	var got string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}

		if strings.HasSuffix(h.Name, "/desc") {
			b, _ := io.ReadAll(tr)
			got = string(b)
		}
	}

	if want := "%FILENAME%\nhello-1-1-any.pkg.tar.zst\n\n%NAME%\nhello\n\n%CSIZE%\n10\n"; got != want {
		t.Errorf("desc = %q, want %q", got, want)
	}
}
