package blob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A file cut short under a hash, as a crash leaves it, is replaced by the next Put of that content.
func TestFSPutReplacesAShortFile(t *testing.T) {
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	body := []byte("the whole blob")
	hash, n, err := s.Put(t.Context(), bytes.NewReader(body))
	if err != nil || n != int64(len(body)) {
		t.Fatalf("put: %d, %v", n, err)
	}

	if err := os.WriteFile(s.path(hash), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Put(t.Context(), bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}

	rc, size, err := s.Open(t.Context(), hash)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rc.Close() }()

	got, _ := io.ReadAll(rc)
	if size != int64(len(body)) || !bytes.Equal(got, body) {
		t.Fatalf("stored %q (%d), want %q", got, size, body)
	}
}

// List reports the blobs and nothing a cut Put left, Stat answers ErrNotFound for a missing one, and a Put of stored
// bytes refreshes their time.
func TestFSListStatAndRefresh(t *testing.T) {
	root := t.TempDir()
	s, err := NewFS(root)
	if err != nil {
		t.Fatal(err)
	}

	hash, _, err := s.Put(t.Context(), bytes.NewReader([]byte("one")))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, ".put-123"), []byte("cut"), 0o600); err != nil {
		t.Fatal(err)
	}

	var seen []string
	if err := s.List(t.Context(), func(b Info) error {
		seen = append(seen, b.Hash)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if len(seen) != 1 || seen[0] != hash {
		t.Fatalf("listed %v, want [%s]", seen, hash)
	}

	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(s.path(hash), old, old); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Put(t.Context(), bytes.NewReader([]byte("one"))); err != nil {
		t.Fatal(err)
	}

	info, err := s.Stat(t.Context(), hash)
	if err != nil || info.Size != 3 || !info.ModTime.After(old.Add(time.Hour)) {
		t.Fatalf("stat = %+v %v, want a refreshed time", info, err)
	}

	if _, err := s.Stat(t.Context(), Hash([]byte("absent"))); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stat of a missing blob = %v", err)
	}
}

// A Put whose context ended stores nothing and leaves no file behind.
func TestFSPutEndsWithItsContext(t *testing.T) {
	dir := t.TempDir()
	s, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := s.Put(ctx, bytes.NewReader([]byte("never stored"))); !errors.Is(err, context.Canceled) {
		t.Fatalf("put with an ended context: %v", err)
	}

	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("left behind: %v %v", entries, err)
	}
}

// A range read gives the bytes asked for, by the store's own and by reading past the start alike.
func TestOpenRange(t *testing.T) {
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	hash, _, err := s.Put(t.Context(), strings.NewReader("0123456789"))
	if err != nil {
		t.Fatal(err)
	}

	for _, store := range []Store{s, plainStore{s}} {
		rc, err := OpenRange(t.Context(), store, hash, 3, 4)
		if err != nil {
			t.Fatal(err)
		}

		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(got) != "3456" {
			t.Errorf("%T: %q", store, got)
		}
	}
}

// plainStore hides a store's range read.
type plainStore struct{ Store }

// List answers the blobs in hash order, what storage check merges with the database's.
func TestFSListInHashOrder(t *testing.T) {
	s, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	checkListOrder(t, s)

	if got, want := s.Locate(Hash([]byte("x"))), filepath.Join(s.root, Hash([]byte("x"))[:2], Hash([]byte("x"))); got != want {
		t.Fatalf("locate = %s, want %s", got, want)
	}
}

// checkListOrder stores some blobs and wants every one listed, in hash order.
func checkListOrder(t *testing.T, s Store) {
	t.Helper()

	want := map[string]bool{}
	for i := range 40 {
		hash, _, err := s.Put(t.Context(), strings.NewReader(fmt.Sprintf("blob %d", i)))
		if err != nil {
			t.Fatal(err)
		}

		want[hash] = true
	}

	var listed []string
	if err := s.List(t.Context(), func(b Info) error {
		listed = append(listed, b.Hash)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if !slices.IsSorted(listed) {
		t.Errorf("listed out of hash order: %v", listed)
	}

	for _, h := range listed {
		delete(want, h)
	}

	if len(want) > 0 {
		t.Errorf("not listed: %v", want)
	}
}
