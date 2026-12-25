// Package pgp is an OpenPGP signing key: made or imported, kept as armored text, and used to sign repository
// indexes, clear signed for an apt InRelease, detached for a Release.gpg, repomd.xml.asc or a pacman .sig.
package pgp

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// The algorithms a key is made with. RSA 4096 is read by every package manager in use, EL7's rpm among them,
// Ed25519 is smaller and faster where the clients are recent.
const (
	RSA4096 = "rsa4096"
	Ed25519 = "ed25519"
)

// Algorithms lists what Generate takes.
var Algorithms = []string{RSA4096, Ed25519}

// ErrProtected is an imported key whose secret is locked with a passphrase.
var ErrProtected = errors.New("the private key is protected by a passphrase, export it without one")

// Key is a signing key with its secret.
type Key struct {
	entity *openpgp.Entity
}

// config signs with SHA-256: apt refuses SHA-1 signatures and every client reads SHA-256.
func config() *packet.Config {
	return &packet.Config{DefaultHash: crypto.SHA256}
}

// Generate makes a key for the identity name <email> with one of Algorithms.
func Generate(name, email, algorithm string) (*Key, error) {
	cfg := config()
	switch algorithm {
	case RSA4096:
		cfg.Algorithm, cfg.RSABits = packet.PubKeyAlgoRSA, 4096
	case Ed25519:
		cfg.Algorithm, cfg.Curve = packet.PubKeyAlgoEdDSA, packet.Curve25519
	default:
		return nil, fmt.Errorf("algorithm must be one of %s", strings.Join(Algorithms, ", "))
	}

	e, err := openpgp.NewEntity(name, "", email, cfg)
	if err != nil {
		return nil, err
	}

	return &Key{entity: e}, nil
}

// Parse reads an armored private key, as PrivateArmored writes it or gpg --export-secret-keys --armor does.
func Parse(armored string) (*Key, error) {
	list, err := openpgp.ReadArmoredKeyRing(strings.NewReader(armored))
	if err != nil {
		return nil, fmt.Errorf("not an armored OpenPGP key: %w", err)
	}

	if len(list) != 1 {
		return nil, fmt.Errorf("expected one key, found %d", len(list))
	}

	e := list[0]
	if e.PrivateKey == nil {
		return nil, errors.New("the key has no private part, export it with --export-secret-keys")
	}

	if e.PrivateKey.Encrypted {
		return nil, ErrProtected
	}

	return &Key{entity: e}, nil
}

// Fingerprint is the primary key's fingerprint, upper case hex as gpg prints it.
func (k *Key) Fingerprint() string {
	return strings.ToUpper(hex.EncodeToString(k.entity.PrimaryKey.Fingerprint))
}

// KeyID is the last 16 hex digits of the fingerprint.
func (k *Key) KeyID() string {
	fp := k.Fingerprint()

	return fp[len(fp)-16:]
}

// Identity is the key's primary user id, name <email>.
func (k *Key) Identity() string {
	if id := k.entity.PrimaryIdentity(); id != nil {
		return id.Name
	}

	return ""
}

// Algorithm names the primary key's algorithm as Generate takes it, or what it is when imported.
func (k *Key) Algorithm() string {
	switch k.entity.PrimaryKey.PubKeyAlgo {
	case packet.PubKeyAlgoRSA, packet.PubKeyAlgoRSASignOnly:
		bits, _ := k.entity.PrimaryKey.BitLength()

		return fmt.Sprintf("rsa%d", bits)
	case packet.PubKeyAlgoEdDSA, packet.PubKeyAlgoEd25519:
		return Ed25519
	default:
		return fmt.Sprintf("algorithm %d", k.entity.PrimaryKey.PubKeyAlgo)
	}
}

// PublicArmored is the public key, armored, what a client adds to its keyring.
func (k *Key) PublicArmored() (string, error) {
	var b bytes.Buffer
	w, err := armor.Encode(&b, openpgp.PublicKeyType, nil)
	if err != nil {
		return "", err
	}

	if err := k.entity.Serialize(w); err != nil {
		return "", err
	}

	if err := w.Close(); err != nil {
		return "", err
	}

	return b.String() + "\n", nil
}

// PublicBinary is the public key unarmored, what apt's signed-by takes as a .gpg file.
func (k *Key) PublicBinary() ([]byte, error) {
	var b bytes.Buffer
	if err := k.entity.Serialize(&b); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// PrivateArmored is the whole key with its secret, armored, which Parse reads back.
func (k *Key) PrivateArmored() (string, error) {
	var b bytes.Buffer
	w, err := armor.Encode(&b, openpgp.PrivateKeyType, nil)
	if err != nil {
		return "", err
	}

	if err := k.entity.SerializePrivateWithoutSigning(w, nil); err != nil {
		return "", err
	}

	if err := w.Close(); err != nil {
		return "", err
	}

	return b.String() + "\n", nil
}

// ClearSign wraps data in a clear signature, as an apt InRelease is. It is made with the key a detached one is, a
// signing subkey when there is one: a primary that only certifies makes signatures gpg refuses.
func (k *Key) ClearSign(data []byte) ([]byte, error) {
	cfg := config()
	signer, ok := k.entity.SigningKey(cfg.Now())
	if !ok || signer.PrivateKey == nil {
		return nil, errors.New("the key has no valid secret key to sign with")
	}

	if signer.PrivateKey.Encrypted {
		return nil, ErrProtected
	}

	var b bytes.Buffer
	w, err := clearsign.Encode(&b, signer.PrivateKey, cfg)
	if err != nil {
		return nil, err
	}

	if _, err := w.Write(data); err != nil {
		return nil, err
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// DetachSign is an armored detached signature of data, as a Release.gpg or a repomd.xml.asc is.
func (k *Key) DetachSign(data []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&b, k.entity, bytes.NewReader(data), config()); err != nil {
		return nil, err
	}

	b.WriteString("\n")

	return b.Bytes(), nil
}

// DetachSignBinary is an unarmored detached signature of data, as a pacman .sig is.
func (k *Key) DetachSignBinary(data []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := openpgp.DetachSign(&b, k.entity, bytes.NewReader(data), config()); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// Verify checks a detached signature, armored or not, of data against the key, for the tests and for an import
// that is checked before it is stored.
func (k *Key) Verify(data, signature []byte) error {
	sig, err := signatureReader(signature)
	if err != nil {
		return err
	}

	_, err = openpgp.CheckDetachedSignature(openpgp.EntityList{k.entity}, bytes.NewReader(data), sig, config())

	return err
}

// Dearmor is the binary form of an armored key or signature, what apt's signed-by takes as a .gpg file.
func Dearmor(armored string) ([]byte, error) {
	block, err := armor.Decode(strings.NewReader(armored))
	if err != nil {
		return nil, err
	}

	return io.ReadAll(block.Body)
}

// ParsePublic reads an armored public key, one that verifies and cannot sign.
func ParsePublic(armored string) (*Key, error) {
	list, err := openpgp.ReadArmoredKeyRing(strings.NewReader(armored))
	if err != nil {
		return nil, fmt.Errorf("not an armored OpenPGP key: %w", err)
	}

	if len(list) != 1 {
		return nil, fmt.Errorf("expected one key, found %d", len(list))
	}

	return &Key{entity: list[0]}, nil
}

// DetachSignReader is an unarmored detached signature of what r holds, read as it streams, as a pacman package's
// .sig is.
func (k *Key) DetachSignReader(r io.Reader) ([]byte, error) {
	var b bytes.Buffer
	if err := openpgp.DetachSign(&b, k.entity, r, config()); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// ErrNotRSA is a key whose secret is no RSA key, which an apk index cannot be signed with.
var ErrNotRSA = errors.New("an apk index is signed with an RSA key, this key is not one")

func (k *Key) rsaKey() (*rsa.PrivateKey, error) {
	if k.entity.PrivateKey == nil {
		return nil, errors.New("the key has no secret")
	}

	priv, ok := k.entity.PrivateKey.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, ErrNotRSA
	}

	return priv, nil
}

// SignPKCS1 signs a digest with the key's RSA secret, PKCS#1 v1.5, as abuild signs an APKINDEX.
func (k *Key) SignPKCS1(hash crypto.Hash, digest []byte) ([]byte, error) {
	priv, err := k.rsaKey()
	if err != nil {
		return nil, err
	}

	return rsa.SignPKCS1v15(rand.Reader, priv, hash, digest)
}

// RSAPublicPEM is the RSA public half as apk keeps it in /etc/apk/keys, a PKIX PEM block, ErrNotRSA for another key.
func (k *Key) RSAPublicPEM() ([]byte, error) {
	pub, ok := k.entity.PrimaryKey.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, ErrNotRSA
	}

	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}

	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}

// RSAKeyName is the file name apk looks the public half up under in /etc/apk/keys, the name the index's signature
// names.
func (k *Key) RSAKeyName() string { return RSAKeyName(k.Fingerprint()) }

// RSAKeyName is the apk key file name of the key with fingerprint.
func RSAKeyName(fingerprint string) string {
	return "pkgyard-" + strings.ToLower(fingerprint[len(fingerprint)-16:]) + ".rsa.pub"
}
