package pkg

import (
	"crypto/md5"  //nolint:gosec // apt and rpm indexes list the MD5 of a file, it identifies, it does not protect.
	"crypto/sha1" //nolint:gosec // as MD5 above, the indexes list it.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// ErrTooLarge is a body past the upload limit.
var ErrTooLarge = errors.New("the file is larger than the upload limit")

// Spooled is an upload written to a temporary file, with the digests the indexes list.
type Spooled struct {
	file   *os.File
	Size   int64
	MD5    string
	SHA1   string
	SHA256 string
	SHA512 string
}

// Spool copies r to a temporary file, at most limit bytes, hashing it on the way.
func Spool(r io.Reader, limit int64) (*Spooled, error) {
	f, err := os.CreateTemp("", "pkgyard-upload-*")
	if err != nil {
		return nil, err
	}

	// The name is never needed again, the open file is all there is.
	_ = os.Remove(f.Name())

	h5, h1, h256, h512 := md5.New(), sha1.New(), sha256.New(), sha512.New() //nolint:gosec // see the imports.
	n, err := io.Copy(io.MultiWriter(f, h5, h1, h256, h512), io.LimitReader(r, limit+1))
	if err == nil && n > limit {
		err = ErrTooLarge
	}

	if err != nil {
		_ = f.Close()

		return nil, err
	}

	return &Spooled{
		file:   f,
		Size:   n,
		MD5:    hex.EncodeToString(h5.Sum(nil)),
		SHA1:   hex.EncodeToString(h1.Sum(nil)),
		SHA256: hex.EncodeToString(h256.Sum(nil)),
		SHA512: hex.EncodeToString(h512.Sum(nil)),
	}, nil
}

// Reader reads the file from its first byte, each call anew.
func (s *Spooled) Reader() io.Reader { return io.NewSectionReader(s.file, 0, s.Size) }

// Section reads the file at any offset, what a zip is opened with.
func (s *Spooled) Section() *io.SectionReader { return io.NewSectionReader(s.file, 0, s.Size) }

// Close removes the file.
func (s *Spooled) Close() error { return s.file.Close() }
