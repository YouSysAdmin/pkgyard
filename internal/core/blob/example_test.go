package blob_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
)

// A blob is stored under the sha256 of its bytes, so the same content is stored once.
func ExampleFS() {
	dir, err := os.MkdirTemp("", "blob")
	if err != nil {
		panic(err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	store, err := blob.NewFS(dir)
	if err != nil {
		panic(err)
	}

	ctx := context.Background()
	hash, size, err := store.Put(ctx, strings.NewReader("hello"))
	if err != nil {
		panic(err)
	}

	fmt.Println(hash == blob.Hash([]byte("hello")), size)

	r, _, err := store.Open(ctx, hash)
	if err != nil {
		panic(err)
	}

	defer func() { _ = r.Close() }()

	data, _ := io.ReadAll(r)
	fmt.Println(string(data))
	// Output:
	// true 5
	// hello
}
