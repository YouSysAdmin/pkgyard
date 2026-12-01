// Package compress tells a gzip, zstd or zip stream by its first bytes and opens the first two, so every reader in
// PkgYard bounds a zstd window the same way.
package compress

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"

	"github.com/klauspost/compress/zstd"
)

// Kind is what a stream's first bytes say it is.
type Kind int

const (
	Plain Kind = iota
	Gzip
	Zstd
	Zip
)

// MaxMemory bounds what a zstd reader allocates, its window included, so a crafted frame cannot fill memory.
const MaxMemory = 256 << 20

var magics = []struct {
	kind  Kind
	magic []byte
}{
	{Gzip, []byte{0x1f, 0x8b}},
	{Zstd, []byte{0x28, 0xb5, 0x2f, 0xfd}},
	{Zip, []byte("PK\x03\x04")},
}

// Sniff reads the kind from the first bytes of a stream, four are enough.
func Sniff(head []byte) Kind {
	for _, m := range magics {
		if bytes.HasPrefix(head, m.magic) {
			return m.kind
		}
	}

	return Plain
}

// Gunzip opens a gzip stream.
func Gunzip(r io.Reader) (io.ReadCloser, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("not a gzip stream: %w", err)
	}

	return gz, nil
}

// Unzstd opens a zstd stream within MaxMemory.
func Unzstd(r io.Reader) (io.ReadCloser, error) {
	zr, err := zstd.NewReader(r, zstd.WithDecoderMaxMemory(MaxMemory))
	if err != nil {
		return nil, fmt.Errorf("not a zstd stream: %w", err)
	}

	return zr.IOReadCloser(), nil
}

// Open is r unpacked by its kind, r as it is for Plain. A zip archive is not a stream and is refused.
func Open(k Kind, r io.Reader) (io.ReadCloser, error) {
	switch k {
	case Gzip:
		return Gunzip(r)
	case Zstd:
		return Unzstd(r)
	case Zip:
		return nil, fmt.Errorf("a zip archive is not a stream")
	default:
		return io.NopCloser(r), nil
	}
}
