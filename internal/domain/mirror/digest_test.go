package mirror

import (
	"crypto/sha1" //nolint:gosec // npm's shasum.
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestIntegrityDigest(t *testing.T) {
	one, long := sha1.Sum([]byte("x")), sha512.Sum512([]byte("x"))
	sha1Word := "sha1-" + base64.StdEncoding.EncodeToString(one[:])
	sha512Word := "sha512-" + base64.StdEncoding.EncodeToString(long[:])
	want := Digest{"sha512", hex.EncodeToString(long[:])}
	for in, want := range map[string]Digest{
		sha512Word:                   want,
		sha1Word + " " + sha512Word:  want,
		sha512Word + "?opt=1":        want,
		sha1Word:                     {"sha1", hex.EncodeToString(one[:])},
		"":                           {},
		"sha512-short":               {},
		"sha512-AAAA":                {},
		"whirlpool-AAAA sha512-====": {},
	} {
		if got := IntegrityDigest(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestByHashDigest(t *testing.T) {
	dir := "dists/bookworm/main/binary-amd64/by-hash/"
	for path, want := range map[string]Digest{
		dir + "SHA256/" + strings.Repeat("ab", 32): {"sha256", strings.Repeat("ab", 32)},
		dir + "SHA512/" + strings.Repeat("ab", 64): {"sha512", strings.Repeat("ab", 64)},
		dir + "MD5Sum/" + strings.Repeat("ab", 16): {"md5", strings.Repeat("ab", 16)},
		dir + "SHA256/ab12":                        {},
		"dists/bookworm/InRelease":                 {},
	} {
		if got := (osPolicy{"apt"}).Digest(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}

	if got := (osPolicy{"rpm"}).Digest(dir + "SHA256/" + strings.Repeat("ab", 32)); got != (Digest{}) {
		t.Errorf("an rpm path: %v", got)
	}
}
