package pgp

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

func TestSignAndReadBack(t *testing.T) {
	k, err := Generate("Pkgyard Test", "test@example.com", Ed25519)
	if err != nil {
		t.Fatal(err)
	}

	if len(k.Fingerprint()) != 40 || k.Algorithm() != Ed25519 || k.Identity() != "Pkgyard Test <test@example.com>" {
		t.Fatalf("key = %s %s %s", k.Fingerprint(), k.Algorithm(), k.Identity())
	}

	armored, err := k.PrivateArmored()
	if err != nil {
		t.Fatal(err)
	}

	back, err := Parse(armored)
	if err != nil || back.Fingerprint() != k.Fingerprint() {
		t.Fatalf("parse: %v", err)
	}

	data := []byte("Origin: pkgyard\nSuite: stable\n")
	sig, err := back.DetachSign(data)
	if err != nil {
		t.Fatal(err)
	}

	if err := k.Verify(data, sig); err != nil {
		t.Fatalf("detached: %v", err)
	}

	if err := k.Verify([]byte("changed"), sig); err == nil {
		t.Fatal("a signature over other data verified")
	}

	bin, _ := back.DetachSignBinary(data)
	if err := k.Verify(data, bin); err != nil {
		t.Fatalf("binary: %v", err)
	}

	clear, err := back.ClearSign(data)
	if err != nil {
		t.Fatal(err)
	}

	block, _ := clearsign.Decode(clear)
	pub, _ := k.PublicArmored()
	ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(pub))
	if err != nil || block == nil || !bytes.Equal(block.Plaintext, data) {
		t.Fatalf("clearsign: %v %q", err, clear)
	}

	if _, err := block.VerifySignature(ring, nil); err != nil {
		t.Fatalf("clearsign verify: %v", err)
	}

	if _, err := Parse(pub); err == nil {
		t.Error("a public key parsed as a signing key")
	}
}

func TestProtectedKeyIsRefused(t *testing.T) {
	k, _ := Generate("x", "x@example.com", Ed25519)
	if err := k.entity.EncryptPrivateKeys([]byte("secret"), nil); err != nil {
		t.Fatal(err)
	}

	armored, _ := k.PrivateArmored()
	if _, err := Parse(armored); !errors.Is(err, ErrProtected) {
		t.Fatalf("protected: %v", err)
	}
}

// A key whose primary only certifies and whose subkey signs, gpg's common layout: the clear signature is the
// subkey's, as the detached one is, or apt refuses the InRelease beside a good Release.gpg.
func TestSigningSubkeySigns(t *testing.T) {
	made, err := Generate("Pkgyard Test", "test@example.com", Ed25519)
	if err != nil {
		t.Fatal(err)
	}

	if err := made.entity.AddSigningSubkey(config()); err != nil {
		t.Fatal(err)
	}

	for _, id := range made.entity.Identities {
		id.SelfSignature.FlagSign = false
	}

	// Written with new self signatures, which carry the flag cleared above.
	var b bytes.Buffer
	w, err := armor.Encode(&b, openpgp.PrivateKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := made.entity.SerializePrivate(w, config()); err != nil {
		t.Fatal(err)
	}

	_ = w.Close()
	k, err := Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}

	data := []byte("Origin: pkgyard\nSuite: stable\n")
	detached, err := k.DetachSign(data)
	if err != nil {
		t.Fatal(err)
	}

	if err := k.Verify(data, detached); err != nil {
		t.Errorf("detached: %v", err)
	}

	signed, err := k.ClearSign(data)
	if err != nil {
		t.Fatal(err)
	}

	block, _ := clearsign.Decode(signed)
	if block == nil {
		t.Fatal("not a clear signed message")
	}

	signer, err := block.VerifySignature(openpgp.EntityList{k.entity}, config())
	if err != nil || signer == nil {
		t.Errorf("clear signed: %v", err)
	}
}
