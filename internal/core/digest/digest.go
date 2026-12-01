// Package digest is sha256 as PkgYard writes it: lowercase hex, 64 characters.
package digest

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
)

// Size is the length of a digest in hex.
const Size = 2 * sha256.Size

// Hex is the sha256 of b.
func Hex(b []byte) string {
	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:])
}

// Reader is the sha256 of what r holds and its size.
func Reader(r io.Reader) (string, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return "", n, err
	}

	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// Valid says s is a digest as Hex writes it.
func Valid(s string) bool {
	if len(s) != Size {
		return false
	}

	for i := range len(s) {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// Normalize is a digest or fingerprint as a person types or a tool prints it, in Hex's form: spaces and a sha256:
// prefix of any case dropped, colons removed, lowercase.
func Normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "sha256:")

	return strings.ReplaceAll(s, ":", "")
}
