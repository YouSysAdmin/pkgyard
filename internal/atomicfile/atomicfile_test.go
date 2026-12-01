package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReadAndRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if _, ok := ReadJSON[map[string]int](path); ok {
		t.Fatal("a missing file read")
	}

	if err := WriteJSON(path, map[string]int{"a": 1}, 0o600); err != nil {
		t.Fatal(err)
	}

	got, ok := ReadJSON[map[string]int](path)
	if !ok || got["a"] != 1 {
		t.Fatalf("got %v %v", got, ok)
	}

	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("a temp file was left: %v", entries)
	}

	if err := Remove(path); err != nil || Remove(path) != nil {
		t.Fatal("removing twice failed")
	}
}
