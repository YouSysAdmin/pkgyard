package arch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// databaseMax bounds a database read to be rewritten, decompressed.
const databaseMax = 1 << 30

// WithoutSignatures is a pacman database, gzip, xz or zstd, with the %PGPSIG% of every desc taken out, gzipped.
// pacman then checks each package against its .sig beside it, which a mirror signing again serves signed by its own
// key, rather than the signature of another key the database carried.
func WithoutSignatures(db []byte) ([]byte, error) {
	plain, err := pkgformat.Decompress(bytes.NewReader(db))
	if err != nil {
		return nil, err
	}

	defer func() { _ = plain.Close() }()

	var b bytes.Buffer
	gz, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	tr := tar.NewReader(io.LimitReader(plain, databaseMax))
	tw := tar.NewWriter(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, err
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}

		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == "desc" {
			data = withoutSection(data, "PGPSIG")
		}

		h.Size = int64(len(data))
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}

		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}

	if err := gz.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// withoutSection drops a %NAME% section of a desc, its values and the blank line after them.
func withoutSection(desc []byte, name string) []byte {
	var out strings.Builder
	skip := false
	for line := range strings.Lines(string(desc)) {
		trimmed := strings.TrimRight(line, "\n")
		switch {
		case trimmed == "%"+name+"%":
			skip = true

			continue
		case skip && trimmed == "":
			skip = false

			continue
		case skip:
			continue
		}

		out.WriteString(line)
	}

	return []byte(out.String())
}
