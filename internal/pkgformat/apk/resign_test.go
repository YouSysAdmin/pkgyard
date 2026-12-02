package apk

import (
	"bytes"
	"crypto"
	"crypto/sha1" //nolint:gosec // the hash of a .SIGN.RSA. signature.
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat/pkgformattest"
)

// The upstream's signature is checked over the hash its entry names, the index is signed again over SHA1.
func TestResignIndexHash(t *testing.T) {
	now := time.Unix(1800000000, 0)
	body, err := gzipTar([]tarFile{{"APKINDEX", []byte("P:hello\n\n")}}, true, now)
	if err != nil {
		t.Fatal(err)
	}

	sum1, sum256 := sha1.Sum(body), sha256.Sum256(body) //nolint:gosec // see the import.
	for _, c := range []struct {
		entry  string
		hash   crypto.Hash
		digest []byte
	}{
		{".SIGN.RSA.up.rsa.pub", crypto.SHA1, sum1[:]},
		{".SIGN.RSA256.up.rsa.pub", crypto.SHA256, sum256[:]},
	} {
		head, err := gzipTar([]tarFile{{c.entry, []byte("UPSIG")}}, false, now)
		if err != nil {
			t.Fatal(err)
		}

		verify := func(hash crypto.Hash, digest, sig []byte) error {
			if hash != c.hash || !bytes.Equal(digest, c.digest) || string(sig) != "UPSIG" {
				return errors.New("not the upstream's signature")
			}

			return nil
		}

		out, err := ResignIndex(append(head, body...), verify, pkgformattest.Signer{}, now)
		if err != nil {
			t.Fatalf("%s: %v", c.entry, err)
		}

		segments := gunzipSegments(t, out)
		if len(segments) != 2 || !bytes.Contains([]byte(segments[0]), []byte(".SIGN.RSA.test.rsa.pub")) {
			t.Errorf("%s: signature segment %q", c.entry, segments)
		}
	}
}
