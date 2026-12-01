package pkgformat

import (
	"crypto"
	"io"
	"slices"
	"time"
)

// IndexInput is one dist of a repository and what its index is built from.
type IndexInput struct {
	// Repo names the repository, Origin the project it is in, both for the fields an index names itself by.
	Repo   string
	Origin string

	Dist     string
	Packages []IndexPackage

	// Arches are the architectures the repository serves, an index built for each whether a package of it is
	// there or not, so a client of any of them finds the packages of every architecture.
	Arches []string

	// Signer signs the index. Every repository has a key, so it is never nil.
	Signer Signer

	// Now is the date the index carries.
	Now time.Time
}

// IndexPackage is a package as an index lists it: where it is, what it is and the digests of its file.
type IndexPackage struct {
	Target
	Name    string
	Version string
	Arch    string
	Summary string
	Path    string
	Size    int64
	MD5     string
	SHA1    string
	SHA256  string
	SHA512  string
	Fields  map[string]any
}

// File is one file of an index, at its path in the repository.
type File struct {
	Path string
	Data []byte
}

// Signer is the OpenPGP key an index is signed with.
type Signer interface {
	// ClearSign wraps data in a clear signature.
	ClearSign(data []byte) ([]byte, error)

	// DetachSign is an armored detached signature of data.
	DetachSign(data []byte) ([]byte, error)

	// DetachSignBinary is an unarmored detached signature of data.
	DetachSignBinary(data []byte) ([]byte, error)

	// DetachSignReader is an unarmored detached signature of what r holds.
	DetachSignReader(r io.Reader) ([]byte, error)

	// SignPKCS1 signs a digest with the key's RSA secret, an error for a key that is not RSA.
	SignPKCS1(hash crypto.Hash, digest []byte) ([]byte, error)

	// RSAKeyName is the name a client keeps the key's RSA public half under.
	RSAKeyName() string
}

// DetachedSigner is a format whose package is signed beside its file, the file left as it is. SignDetached signs what
// r holds and keeps the signature in m.Fields, where the index and the server read it.
type DetachedSigner interface {
	SignDetached(r io.Reader, m *Meta, signer Signer) error
}

// RSAIndexer is a format whose index is signed with an RSA key, which a repository of it must have.
type RSAIndexer interface {
	NeedsRSA()
}

// FieldDetachedSig is the key of Meta.Fields a DetachedSigner keeps the package's signature under, base64 of the
// unarmored signature, served as the package's path with .sig.
const FieldDetachedSig = "detached_sig"

// FieldSigned is the key of Meta.Fields a PackageSigner sets, true for a package that came with a signature.
const FieldSigned = "signed"

// PackageSigner is a format whose package files carry their own signature, which the server can write into a file
// on upload with the repository's key.
type PackageSigner interface {
	// SignPackage writes the package read from r to w, signed by signer in place of any signature it had.
	SignPackage(r io.Reader, w io.Writer, signer Signer) error

	// ContentDigest is the sha256 hex of what SignPackage leaves as it is: the same for a package unsigned, signed by
	// its vendor or by any key here, so the same package sent again is told however it was signed.
	ContentDigest(r io.Reader) (string, error)
}

// IndexArches are the architectures an index is built for: the repository's and every one a package has, sorted,
// the format's word for every architecture left out. With neither, that word alone, so a dist of such packages
// still has an index.
func IndexArches(pkgs []IndexPackage, configured []string, anyArch string) []string {
	var out []string
	add := func(a string) {
		if a != "" && a != anyArch && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}

	for _, a := range configured {
		add(a)
	}

	for _, p := range pkgs {
		add(p.Arch)
	}

	if len(out) == 0 {
		return []string{anyArch}
	}

	slices.Sort(out)

	return out
}
