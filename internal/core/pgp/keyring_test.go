package pgp

import (
	"bytes"
	"crypto"
	"crypto/sha1" //nolint:gosec // apk signs over SHA1.
	"strings"
	"testing"
)

func TestKeyring(t *testing.T) {
	upstream, err := Generate("upstream", "up@example.com", Ed25519)
	if err != nil {
		t.Fatal(err)
	}

	other, err := Generate("other", "other@example.com", Ed25519)
	if err != nil {
		t.Fatal(err)
	}

	armored, _ := upstream.PublicArmored()
	binary, _ := upstream.PublicBinary()
	for _, in := range [][]byte{[]byte(armored), binary} {
		ring, err := ParseKeyring(in)
		if err != nil || len(ring.Fingerprints()) != 1 || ring.Fingerprints()[0] != upstream.Fingerprint() {
			t.Fatalf("ParseKeyring = %v %v", ring, err)
		}
	}

	if secret, _ := upstream.PrivateArmored(); secret != "" {
		if _, err := ParseKeyring([]byte(secret)); err == nil {
			t.Error("a secret key was taken as the upstream's")
		}
	}

	ring, _ := ParseKeyring([]byte(armored))
	stored, err := ring.Armored()
	if err != nil {
		t.Fatal(err)
	}

	if again, err := ParseKeyring([]byte(stored)); err != nil || again.Fingerprints()[0] != upstream.Fingerprint() {
		t.Errorf("the stored keyring reads back as %v %v", again, err)
	}

	release := []byte("Origin: acme\nSuite: trixie\nSHA256:\n 00 1 main/binary-amd64/Packages\n")
	signed, _ := upstream.ClearSign(release)
	text, err := ring.VerifyClearSigned(signed)
	if err != nil || !bytes.Equal(bytes.TrimRight(text, "\n"), bytes.TrimRight(release, "\n")) {
		t.Errorf("VerifyClearSigned = %q %v", text, err)
	}

	forged, _ := other.ClearSign(release)
	if _, err := ring.VerifyClearSigned(forged); err == nil {
		t.Error("another key's signature was taken")
	}

	tampered := bytes.Replace(signed, []byte("Suite: trixie"), []byte("Suite: sid"), 1)
	if _, err := ring.VerifyClearSigned(tampered); err == nil {
		t.Error("a changed text was taken")
	}

	sig, _ := upstream.DetachSign(release)
	if err := ring.Verify(release, sig); err != nil {
		t.Errorf("Verify: %v", err)
	}

	if err := ring.Verify(append(release, 'x'), sig); err == nil {
		t.Error("a detached signature of other bytes was taken")
	}
}

// apk's keys are RSA PEM blocks, the index signed PKCS#1 over its SHA1.
func TestKeyringRSA(t *testing.T) {
	key, err := Generate("upstream", "up@example.com", RSA4096)
	if err != nil {
		t.Fatal(err)
	}

	pemKey, _ := key.RSAPublicPEM()
	ring, err := ParseKeyring(pemKey)
	if err != nil || !ring.IsRSA() || !strings.HasPrefix(ring.Fingerprints()[0], "sha256:") {
		t.Fatalf("ParseKeyring = %v %v", ring, err)
	}

	stored, _ := ring.Armored()
	if again, err := ParseKeyring([]byte(stored)); err != nil || again.Fingerprints()[0] != ring.Fingerprints()[0] {
		t.Errorf("the stored keys read back as %v %v", again, err)
	}

	digest := sha1.Sum([]byte("index")) //nolint:gosec // apk's choice.
	sig, _ := key.SignPKCS1(crypto.SHA1, digest[:])
	if err := ring.VerifyPKCS1(crypto.SHA1, digest[:], sig); err != nil {
		t.Errorf("VerifyPKCS1: %v", err)
	}

	other := sha1.Sum([]byte("another index")) //nolint:gosec // apk's choice.
	if ring.VerifyPKCS1(crypto.SHA1, other[:], sig) == nil {
		t.Error("a signature of another digest was taken")
	}
}

func TestKeyringOfSeveralArmoredBlocks(t *testing.T) {
	var armored []string
	var want []string
	for _, name := range []string{"first", "second"} {
		k, err := Generate(name, name+"@example.com", Ed25519)
		if err != nil {
			t.Fatal(err)
		}

		a, _ := k.PublicArmored()
		armored = append(armored, a)
		want = append(want, k.Fingerprint())
	}

	ring, err := ParseKeyring([]byte(strings.Join(armored, "\n")))
	if err != nil {
		t.Fatal(err)
	}

	if got := ring.Fingerprints(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Fingerprints = %v, want %v", got, want)
	}
}
