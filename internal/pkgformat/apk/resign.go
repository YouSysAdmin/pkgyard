package apk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/sha1" //nolint:gosec // abuild signs an index over the SHA1 of its compressed segment, the format's choice.
	_ "crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// ResignIndex signs an APKINDEX.tar.gz again: verify checks the signature of its first segment over the SHA1 or
// SHA-256 of the index segment after it, then that segment is signed by signer in a signature segment of its own,
// the index segment kept as it is.
func ResignIndex(data []byte, verify func(hash crypto.Hash, digest, sig []byte) error, signer pkgformat.Signer,
	now time.Time,
) ([]byte, error) {
	// A bytes.Reader is read by gzip byte by byte, so it stops at the end of the first segment.
	r := bytes.NewReader(data)
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("the APKINDEX: %w", err)
	}

	gz.Multistream(false)
	head, err := io.ReadAll(io.LimitReader(gz, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("the APKINDEX's signature segment: %w", err)
	}

	body := data[len(data)-r.Len():]
	hash, sig, err := signatureOf(head)
	if err != nil {
		return nil, err
	}

	h := hash.New()
	h.Write(body)
	if err := verify(hash, h.Sum(nil), sig); err != nil {
		return nil, err
	}

	digest := sha1.Sum(body) //nolint:gosec // see the import.
	own, err := signer.SignPKCS1(crypto.SHA1, digest[:])
	if err != nil {
		return nil, fmt.Errorf("signing the APKINDEX: %w", err)
	}

	signed, err := gzipTar([]tarFile{{".SIGN.RSA." + signer.RSAKeyName(), own}}, false, now)
	if err != nil {
		return nil, err
	}

	return append(signed, body...), nil
}

// signatureOf reads the RSA signature out of a signature segment's tar, which has no end blocks, with the hash it
// is over: .SIGN.RSA256. is PKCS#1 over SHA-256, .SIGN.RSA. over SHA1.
func signatureOf(head []byte) (crypto.Hash, []byte, error) {
	tr := tar.NewReader(bytes.NewReader(head))
	for {
		h, err := tr.Next()
		if err != nil {
			return 0, nil, errors.New("the APKINDEX has no RSA signature")
		}

		var hash crypto.Hash
		switch {
		case strings.HasPrefix(h.Name, ".SIGN.RSA256."):
			hash = crypto.SHA256
		case strings.HasPrefix(h.Name, ".SIGN.RSA."):
			hash = crypto.SHA1
		default:
			continue
		}

		sig, err := io.ReadAll(io.LimitReader(tr, 64<<10))

		return hash, sig, err
	}
}
