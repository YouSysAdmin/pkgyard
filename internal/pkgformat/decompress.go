package pkgformat

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// maxDecoderMemory bounds what a zstd window may claim, far above what a package is built with.
const maxDecoderMemory = 256 << 20

var (
	magicGzip = []byte{0x1f, 0x8b}
	magicXZ   = []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}
	magicZstd = []byte{0x28, 0xb5, 0x2f, 0xfd}
)

// Compression is the file extension of the compression head starts with, .gz, .xz or .zst, empty for none.
func Compression(head []byte) string {
	switch {
	case bytes.HasPrefix(head, magicGzip):
		return ".gz"
	case bytes.HasPrefix(head, magicXZ):
		return ".xz"
	case bytes.HasPrefix(head, magicZstd):
		return ".zst"
	default:
		return ""
	}
}

// Gzip compresses data at the best level without a name or a time, so the same data compresses to the same bytes.
func Gzip(data []byte) ([]byte, error) {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	if _, err := w.Write(data); err != nil {
		return nil, err
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// Decompress reads r through the decompressor its first bytes name, gzip, xz or zstd, or as it is when they name
// none. Close releases what the decompressor holds, it does not close r.
func Decompress(r io.Reader) (io.ReadCloser, error) {
	br := bufio.NewReader(r)
	head, _ := br.Peek(len(magicXZ))
	switch Compression(head) {
	case ".gz":
		return gzip.NewReader(br)
	case ".xz":
		x, err := xz.NewReader(br)
		if err != nil {
			return nil, err
		}

		return io.NopCloser(x), nil
	case ".zst":
		z, err := zstd.NewReader(br, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDecoderMemory),
			zstd.WithDecoderMaxWindow(maxDecoderMemory))
		if err != nil {
			return nil, err
		}

		return z.IOReadCloser(), nil
	default:
		return io.NopCloser(br), nil
	}
}
