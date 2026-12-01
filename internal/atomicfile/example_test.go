package atomicfile_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/yousysadmin/pkgyard/internal/atomicfile"
)

// A state file is written whole and read back typed, a missing or broken file reads as not found.
func ExampleWriteJSON() {
	dir, err := os.MkdirTemp("", "atomicfile")
	if err != nil {
		panic(err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	type state struct {
		Bundle string `json:"bundle"`
	}

	path := filepath.Join(dir, "current.json")
	if err := atomicfile.WriteJSON(path, state{Bundle: "abc123"}, 0o600); err != nil {
		panic(err)
	}

	got, ok := atomicfile.ReadJSON[state](path)
	fmt.Println(ok, got.Bundle)

	_, ok = atomicfile.ReadJSON[state](filepath.Join(dir, "missing.json"))
	fmt.Println(ok)
	// Output:
	// true abc123
	// false
}
