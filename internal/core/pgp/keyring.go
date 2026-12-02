package pgp

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/yousysadmin/pkgyard/internal/core/digest"
)

// keyringMax bounds the public keys a keyring is read from, a distribution's keyring is tens of KB.
const keyringMax = 1 << 20

// Keyring is the public keys an upstream signs with, one or several, what a mirror checks the upstream's
// signatures against before it signs them again: OpenPGP keys, or the RSA keys apk signs its indexes with.
type Keyring struct {
	list openpgp.EntityList
	rsa  []*rsa.PublicKey
}

// ParseKeyring reads public keys: OpenPGP ones armored or binary, as apt's signed-by takes them, or RSA ones as PEM
// blocks, as apk keeps them in /etc/apk/keys. A secret key is refused, a keyring is the upstream's public half.
func ParseKeyring(data []byte) (*Keyring, error) {
	if len(data) > keyringMax {
		return nil, errors.New("the keyring is larger than 1 MiB")
	}

	if bytes.Contains(data, []byte("-----BEGIN PUBLIC KEY-----")) {
		return parseRSA(data)
	}

	var list openpgp.EntityList
	var err error
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN")) {
		list, err = readArmoredKeyRing(data)
	} else {
		list, err = openpgp.ReadKeyRing(bytes.NewReader(data))
	}

	if err != nil {
		return nil, fmt.Errorf("not an OpenPGP public key: %w", err)
	}

	if len(list) == 0 {
		return nil, errors.New("no OpenPGP key found")
	}

	for _, e := range list {
		if e.PrivateKey != nil {
			return nil, errors.New("a secret key was given, the upstream's public key is wanted")
		}
	}

	return &Keyring{list: list}, nil
}

// readArmoredKeyRing reads every armored block of data, keys exported one after another as a keyring file holds them.
func readArmoredKeyRing(data []byte) (openpgp.EntityList, error) {
	// Decode reuses a bufio.Reader this large, so each block starts where the last one ended.
	r := bufio.NewReader(bytes.NewReader(data))
	var list openpgp.EntityList
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) && len(list) > 0 {
			return list, nil
		}

		if err != nil {
			return nil, err
		}

		if block.Type != openpgp.PublicKeyType && block.Type != openpgp.PrivateKeyType {
			return nil, fmt.Errorf("a %s block was given, a public key is wanted", block.Type)
		}

		keys, err := openpgp.ReadKeyRing(block.Body)
		if err != nil {
			return nil, err
		}

		if _, err := io.Copy(io.Discard, block.Body); err != nil {
			return nil, err
		}

		list = append(list, keys...)
	}
}

// signatureReader is a detached signature as its packets, dearmored when armored.
func signatureReader(signature []byte) (io.Reader, error) {
	if !bytes.HasPrefix(bytes.TrimSpace(signature), []byte("-----BEGIN")) {
		return bytes.NewReader(signature), nil
	}

	block, err := armor.Decode(bytes.NewReader(signature))
	if err != nil {
		return nil, err
	}

	return block.Body, nil
}

// parseRSA reads PEM blocks of RSA public keys.
func parseRSA(data []byte) (*Keyring, error) {
	ring := &Keyring{}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}

		if block.Type != "PUBLIC KEY" {
			return nil, fmt.Errorf("a %s block was given, an RSA public key is wanted", block.Type)
		}

		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("not an RSA public key: %w", err)
		}

		pub, ok := key.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("not an RSA public key")
		}

		ring.rsa = append(ring.rsa, pub)
	}

	if len(ring.rsa) == 0 {
		return nil, errors.New("no RSA public key found")
	}

	return ring, nil
}

// IsRSA reports whether the keyring holds RSA keys, apk's, rather than OpenPGP ones.
func (k *Keyring) IsRSA() bool { return len(k.rsa) > 0 }

// Fingerprints are the keys' fingerprints: an OpenPGP key's in upper case hex, as gpg prints it, an RSA key's as
// the SHA-256 of its public half, sha256:<hex>.
func (k *Keyring) Fingerprints() []string {
	out := make([]string, 0, len(k.list)+len(k.rsa))
	for _, e := range k.list {
		out = append(out, (&Key{entity: e}).Fingerprint())
	}

	for _, pub := range k.rsa {
		der, _ := x509.MarshalPKIXPublicKey(pub)
		out = append(out, "sha256:"+digest.Hex(der))
	}

	return out
}

// Armored is the keyring as it is stored: one armored block of OpenPGP keys, or the RSA keys' PEM blocks.
func (k *Keyring) Armored() (string, error) {
	if k.IsRSA() {
		var b bytes.Buffer
		for _, pub := range k.rsa {
			der, err := x509.MarshalPKIXPublicKey(pub)
			if err != nil {
				return "", err
			}

			_ = pem.Encode(&b, &pem.Block{Type: "PUBLIC KEY", Bytes: der})
		}

		return b.String(), nil
	}

	var b bytes.Buffer
	w, err := armor.Encode(&b, openpgp.PublicKeyType, nil)
	if err != nil {
		return "", err
	}

	for _, e := range k.list {
		if err := e.Serialize(w); err != nil {
			return "", err
		}
	}

	if err := w.Close(); err != nil {
		return "", err
	}

	return b.String() + "\n", nil
}

// VerifyClearSigned checks a clear signed file, as an apt InRelease is, by one of the keys, and answers the text it
// signs.
func (k *Keyring) VerifyClearSigned(data []byte) ([]byte, error) {
	block, rest := clearsign.Decode(data)
	if block == nil {
		return nil, errors.New("not a clear signed file")
	}

	if len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("text follows the signature")
	}

	if _, err := openpgp.CheckDetachedSignature(k.list, bytes.NewReader(block.Bytes), block.ArmoredSignature.Body,
		config()); err != nil {
		return nil, fmt.Errorf("the signature is not by the upstream's key: %w", err)
	}

	return block.Plaintext, nil
}

// VerifyPKCS1 checks an RSA signature, PKCS#1 v1.5, of a digest by one of the RSA keys, as an APKINDEX's is.
func (k *Keyring) VerifyPKCS1(hash crypto.Hash, digest, signature []byte) error {
	for _, pub := range k.rsa {
		if rsa.VerifyPKCS1v15(pub, hash, digest, signature) == nil {
			return nil
		}
	}

	return errors.New("the signature is not by the upstream's key")
}

// Verify checks a detached signature, armored or not, of data by one of the keys, as a Release.gpg is.
func (k *Keyring) Verify(data, signature []byte) error {
	return k.VerifyReader(bytes.NewReader(data), signature)
}

// VerifyReader checks a detached signature, armored or not, of what r holds, read as it streams, as a pacman
// package's .sig is.
func (k *Keyring) VerifyReader(r io.Reader, signature []byte) error {
	sig, err := signatureReader(signature)
	if err != nil {
		return err
	}

	if _, err := openpgp.CheckDetachedSignature(k.list, r, sig, config()); err != nil {
		return fmt.Errorf("the signature is not by the upstream's key: %w", err)
	}

	return nil
}
