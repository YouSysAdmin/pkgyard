package compress

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestSniffAndOpen(t *testing.T) {
	var gz, zs bytes.Buffer
	gw := gzip.NewWriter(&gz)
	_, _ = gw.Write([]byte("hello"))
	_ = gw.Close()

	zw, _ := zstd.NewWriter(&zs)
	_, _ = zw.Write([]byte("hello"))
	_ = zw.Close()

	for _, c := range []struct {
		data []byte
		kind Kind
	}{{gz.Bytes(), Gzip}, {zs.Bytes(), Zstd}, {[]byte("hello"), Plain}} {
		if k := Sniff(c.data); k != c.kind {
			t.Fatalf("Sniff = %v, want %v", k, c.kind)
		}

		r, err := Open(c.kind, bytes.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}

		got, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil || string(got) != "hello" {
			t.Fatalf("kind %v: %q %v", c.kind, got, err)
		}
	}

	if Sniff([]byte("PK\x03\x04rest")) != Zip {
		t.Fatal("zip")
	}

	if _, err := Gunzip(bytes.NewReader([]byte("plain"))); err == nil {
		t.Fatal("plain text opened as gzip")
	}
}
