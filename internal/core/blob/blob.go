// Package blob stores content addressed bytes: uploaded packages and published repository indexes.
// The key is the sha256 of the content, so a blob is immutable and a second Put of the same bytes is a no-op.
package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/atomicfile"
	"github.com/yousysadmin/pkgyard/internal/core/digest"
)

// ErrNotFound is returned by Get and Open for an unknown hash.
var ErrNotFound = errors.New("blob not found")

// Info is a stored blob as a listing sees it. ModTime is when it was last stored.
type Info struct {
	Hash    string
	Size    int64
	ModTime time.Time
}

// Store is what the server keeps blobs in: FS on one machine or a shared volume, S3 for several servers.
type Store interface {
	// Put stores the bytes and returns their hash. A Put of bytes already stored refreshes their time, which the
	// sweep of blobs no row names reads. Every method ends with its ctx: a request that went away or a server that
	// stops does not wait for the store.
	Put(ctx context.Context, r io.Reader) (hash string, size int64, err error)

	// Open streams a blob. The ctx bounds the stream too, it lives until the reader is closed.
	Open(ctx context.Context, hash string) (io.ReadCloser, int64, error)

	// Stat describes one blob, ErrNotFound for a missing one.
	Stat(ctx context.Context, hash string) (Info, error)

	// List calls fn for every blob in hash order, what a check merges with the hashes the database names.
	List(ctx context.Context, fn func(Info) error) error

	// Locate says where the blob is kept, a file path or an s3:// URL, for an operator to find it.
	Locate(hash string) string

	// Delete removes a blob. A missing one is not an error.
	Delete(ctx context.Context, hash string) error
}

// Presigner is a store a client may read a blob from directly, by a URL that works for a while without credentials.
type Presigner interface {
	PresignGet(ctx context.Context, hash string, ttl time.Duration) (string, error)
}

// ValidHash reports whether s is a sha256 hex digest.
func ValidHash(s string) bool { return digest.Valid(s) }

// FS stores blobs under root as root/ab/abcdef... so one directory never holds every file.
type FS struct {
	root string
}

// NewFS creates the root if needed.
func NewFS(root string) (*FS, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}

	return &FS{root: root}, nil
}

func (s *FS) path(hash string) string {
	return filepath.Join(s.root, filepath.FromSlash(shard(hash)))
}

// Locate is the blob's file path.
func (s *FS) Locate(hash string) string { return s.path(hash) }

// shard is where a blob lives under the store's root, ab/abcdef..., so one directory never holds every blob.
func shard(hash string) string {
	if len(hash) < 2 {
		return hash
	}

	return hash[:2] + "/" + hash
}

// untilDone reads r until ctx ends, which a read then answers with the ctx's error.
type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u untilDone) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}

	return u.r.Read(p)
}

// spool copies r into a temp file in dir (the system's when empty) while hashing it, until ctx ends. The file is
// the caller's to close and remove.
func spool(ctx context.Context, dir, pattern string, r io.Reader) (tmp *os.File, hash string, size int64, err error) {
	if err = ctx.Err(); err != nil {
		return nil, "", 0, err
	}

	if tmp, err = os.CreateTemp(dir, pattern); err != nil {
		return nil, "", 0, err
	}

	h := sha256.New()
	if size, err = io.Copy(io.MultiWriter(tmp, h), untilDone{ctx, r}); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())

		return nil, "", 0, err
	}

	return tmp, hex.EncodeToString(h.Sum(nil)), size, nil
}

// Put writes to a temp file while hashing, then renames into place. The bytes are on the disk before the name is:
// a file under a hash is whole, and one of another size, cut by a crash of an earlier writer, is replaced.
func (s *FS) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	tmp, hash, n, err := spool(ctx, s.root, putPrefix+"*", r)
	if err != nil {
		return "", 0, err
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	dst := s.path(hash)
	if info, err := os.Stat(dst); err == nil && info.Size() == n {
		_ = tmp.Close()
		now := time.Now()
		_ = os.Chtimes(dst, now, now)

		return hash, n, nil
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()

		return "", 0, err
	}

	if err := tmp.Close(); err != nil {
		return "", 0, err
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return "", 0, err
	}

	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", 0, err
	}

	atomicfile.SyncDir(filepath.Dir(dst))

	return hash, n, nil
}

// Open streams a blob.
func (s *FS) Open(_ context.Context, hash string) (io.ReadCloser, int64, error) {
	if !ValidHash(hash) {
		return nil, 0, fmt.Errorf("%w: bad hash %q", ErrNotFound, hash)
	}

	f, err := os.Open(s.path(hash))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, ErrNotFound
		}

		return nil, 0, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()

		return nil, 0, err
	}

	return f, info.Size(), nil
}

// Stat describes one blob.
func (s *FS) Stat(_ context.Context, hash string) (Info, error) {
	if !ValidHash(hash) {
		return Info{}, ErrNotFound
	}

	info, err := os.Stat(s.path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return Info{}, ErrNotFound
	}

	if err != nil {
		return Info{}, err
	}

	return Info{Hash: hash, Size: info.Size(), ModTime: info.ModTime()}, nil
}

// List walks the hash directories in name order, a file of another name (a Put cut short) is not a blob.
func (s *FS) List(ctx context.Context, fn func(Info) error) error {
	return filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		name := d.Name()
		if d.IsDir() || !ValidHash(name) || filepath.Dir(path) != filepath.Join(s.root, name[:2]) {
			return nil
		}

		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		return fn(Info{Hash: name, Size: info.Size(), ModTime: info.ModTime()})
	})
}

// Tidier is a store that keeps files of its own beside the blobs and can clear the stale ones.
type Tidier interface {
	// Tidy removes what a Put cut short left behind before cutoff.
	Tidy(cutoff time.Time) error
}

// putPrefix names the file a Put writes before it is renamed to its hash.
const putPrefix = ".put-"

// Tidy removes the temporary files of Puts that never finished, a crash or a full disk, older than cutoff.
func (s *FS) Tidy(cutoff time.Time) error {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), putPrefix) {
			continue
		}

		if info, err := e.Info(); err != nil || !info.ModTime().Before(cutoff) {
			continue
		}

		if err := os.Remove(filepath.Join(s.root, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	return nil
}

// Delete removes a blob.
func (s *FS) Delete(_ context.Context, hash string) error {
	if !ValidHash(hash) {
		return nil
	}

	err := os.Remove(s.path(hash))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}

// Hash returns the sha256 hex of data, the key Put would produce.
func Hash(data []byte) string {
	return digest.Hex(data)
}

// Ranger is a store that reads part of a blob without the rest: a file seeked, an object asked with a Range.
type Ranger interface {
	OpenRange(ctx context.Context, hash string, offset, length int64) (io.ReadCloser, error)
}

// OpenRange streams length bytes of a blob from offset, by the store's own range read when it has one and by reading
// past the start otherwise.
func OpenRange(ctx context.Context, s Store, hash string, offset, length int64) (io.ReadCloser, error) {
	if r, ok := s.(Ranger); ok {
		return r.OpenRange(ctx, hash, offset, length)
	}

	rc, _, err := s.Open(ctx, hash)
	if err != nil {
		return nil, err
	}

	if _, err := io.CopyN(io.Discard, rc, offset); err != nil {
		_ = rc.Close()

		return nil, err
	}

	return limitedCloser{io.LimitReader(rc, length), rc}, nil
}

// limitedCloser reads a limit of a stream and closes the stream.
type limitedCloser struct {
	io.Reader
	io.Closer
}

// OpenRange seeks the file to offset.
func (s *FS) OpenRange(_ context.Context, hash string, offset, length int64) (io.ReadCloser, error) {
	if !ValidHash(hash) {
		return nil, fmt.Errorf("%w: bad hash %q", ErrNotFound, hash)
	}

	f, err := os.Open(s.path(hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}

	if err != nil {
		return nil, err
	}

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()

		return nil, err
	}

	return limitedCloser{io.LimitReader(f, length), f}, nil
}
