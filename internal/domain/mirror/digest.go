package mirror

import (
	"crypto/md5"  //nolint:gosec // apt's by-hash names files by it too, and it still tells a broken download.
	"crypto/sha1" //nolint:gosec // as MD5 above, and npm's shasum of versions published before integrity.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"hash"
	"strings"
)

// ErrMismatch is a file that is not the one its digest names, refused before it is cached.
var ErrMismatch = errors.New("the upstream sent another file than its index lists")

// Digest is what a file is checked against: the algorithm, sha256 for one, and the hex. The zero one checks nothing.
type Digest struct {
	Algo, Hex string
}

// digests are the algorithms an upstream's index may name a file by.
var digests = map[string]func() hash.Hash{
	"md5": md5.New, "sha1": sha1.New, "sha256": sha256.New, "sha384": sha512.New384, "sha512": sha512.New,
}

// NewDigest is a digest of the hex an index gives, the zero one for an algorithm not known or a hex not of its length.
func NewDigest(algo, sum string) Digest {
	algo, sum = strings.ToLower(algo), strings.ToLower(sum)
	raw, err := hex.DecodeString(sum)
	if fn, ok := digests[algo]; !ok || err != nil || len(raw) != fn().Size() {
		return Digest{}
	}

	return Digest{Algo: algo, Hex: sum}
}

// IntegrityDigest is the strongest digest of a Subresource Integrity string, npm's dist.integrity: algorithm-base64
// words, each with options after a ?. The zero one when it has none.
func IntegrityDigest(integrity string) Digest {
	var best Digest
	for word := range strings.FieldsSeq(integrity) {
		algo, sum, _ := strings.Cut(word, "-")
		sum, _, _ = strings.Cut(sum, "?")
		raw, err := base64.StdEncoding.DecodeString(sum)
		if err != nil {
			continue
		}

		// The longer the digest the stronger, of those an integrity may name.
		if d := NewDigest(algo, hex.EncodeToString(raw)); len(d.Hex) > len(best.Hex) {
			best = d
		}
	}

	return best
}

// hasher is a new hash of the digest's algorithm, nil for the zero one.
func (d Digest) hasher() hash.Hash {
	if fn, ok := digests[d.Algo]; ok {
		return fn()
	}

	return nil
}
