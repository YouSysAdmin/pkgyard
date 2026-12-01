package servercli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
)

func putBlobs(t *testing.T, s blob.Store, n int) []string {
	t.Helper()
	var hashes []string
	for i := range n {
		hash, _, err := s.Put(t.Context(), bytes.NewReader(fmt.Appendf(nil, "blob %d %s", i, strings.Repeat("x", i*100))))
		if err != nil {
			t.Fatal(err)
		}

		hashes = append(hashes, hash)
	}

	return hashes
}

func checkCopied(t *testing.T, src, dst blob.Store, hashes []string) {
	t.Helper()
	for _, h := range hashes {
		want, _, err := src.Open(t.Context(), h)
		if err != nil {
			t.Fatal(err)
		}

		a, _ := io.ReadAll(want)
		_ = want.Close()

		got, _, err := dst.Open(t.Context(), h)
		if err != nil {
			t.Fatalf("blob %s not in the target: %v", h[:12], err)
		}

		b, _ := io.ReadAll(got)
		_ = got.Close()
		if !bytes.Equal(a, b) {
			t.Fatalf("blob %s differs in the target", h[:12])
		}
	}
}

// Every blob is copied, a second run copies nothing, a copy cut short is copied again and a damaged source blob
// fails alone while the rest go on.
func TestMigrateBlobs(t *testing.T) {
	srcRoot, dstRoot := t.TempDir(), t.TempDir()
	src, err := blob.NewFS(srcRoot)
	if err != nil {
		t.Fatal(err)
	}

	dst, err := blob.NewFS(dstRoot)
	if err != nil {
		t.Fatal(err)
	}

	hashes := putBlobs(t, src, 20)
	noFail := func(hash string, err error) { t.Fatalf("%s: %v", hash, err) }

	res, err := migrateBlobs(t.Context(), src, dst, noFail)
	if err != nil || res.copied != 20 || res.skipped != 0 {
		t.Fatalf("first run = %+v %v", res, err)
	}

	checkCopied(t, src, dst, hashes)

	if res, err := migrateBlobs(t.Context(), src, dst, noFail); err != nil || res.copied != 0 || res.skipped != 20 {
		t.Fatalf("second run = %+v %v", res, err)
	}

	cut := hashes[5]
	if err := os.WriteFile(filepath.Join(dstRoot, cut[:2], cut), []byte("bl"), 0o600); err != nil {
		t.Fatal(err)
	}

	damaged := hashes[7]
	if err := os.WriteFile(filepath.Join(srcRoot, damaged[:2], damaged), []byte("other bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(dstRoot, damaged[:2], damaged)); err != nil {
		t.Fatal(err)
	}

	var failed []string
	res, err = migrateBlobs(t.Context(), src, dst, func(hash string, _ error) { failed = append(failed, hash) })
	if err != nil || res.copied != 1 || res.skipped != 18 || res.failed != 1 || len(failed) != 1 || failed[0] != damaged {
		t.Fatalf("run over a cut copy and a damaged source = %+v %v %v", res, failed, err)
	}

	checkCopied(t, src, dst, []string{cut})
}

// From fs into S3 and back, against a real store: task test-s3 runs it on rustfs.
func TestMigrateBlobsS3(t *testing.T) {
	raw := os.Getenv("PKGYARD_TEST_S3")
	if raw == "" {
		t.Skip("PKGYARD_TEST_S3 not set")
	}

	userinfo, rest, _ := strings.Cut(strings.TrimPrefix(raw, "http://"), "@")
	endpoint, bucket, _ := strings.Cut(rest, "/")
	key, secret, _ := strings.Cut(userinfo, ":")

	s3, err := blob.NewS3(t.Context(), blob.S3Config{Bucket: bucket, Endpoint: "http://" + endpoint, AccessKeyID: key,
		SecretAccessKey: secret, Prefix: "migrate-" + ids.New() + "/"})
	if err != nil {
		t.Fatal(err)
	}

	src, err := blob.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	back, err := blob.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	hashes := putBlobs(t, src, 12)
	noFail := func(hash string, err error) { t.Fatalf("%s: %v", hash, err) }
	t.Cleanup(func() {
		for _, h := range hashes {
			_ = s3.Delete(context.Background(), h)
		}
	})

	if res, err := migrateBlobs(t.Context(), src, s3, noFail); err != nil || res.copied != 12 {
		t.Fatalf("fs to s3 = %+v %v", res, err)
	}

	if res, err := migrateBlobs(t.Context(), src, s3, noFail); err != nil || res.skipped != 12 {
		t.Fatalf("fs to s3 again = %+v %v", res, err)
	}

	if res, err := migrateBlobs(t.Context(), s3, back, noFail); err != nil || res.copied != 12 {
		t.Fatalf("s3 to fs = %+v %v", res, err)
	}

	checkCopied(t, src, back, hashes)
}
