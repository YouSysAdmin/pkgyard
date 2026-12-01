package crypto

import "testing"

// The subkeys never change for a secret: they encrypt what is stored, sign sessions and the relay, so a different
// derivation would lock an installation out of its own data. These are the values golang.org/x/crypto/hkdf gave.
func TestDeriveKeyIsStable(t *testing.T) {
	const secret = "operator-secret-for-the-golden-values"
	for label, want := range map[string]string{
		KeyAtRest:       "4d1b523b9031fc7b1b0d3a83a309e9afe41854907df8b42358ba8085cd9ebcba",
		KeySession:      "eefb1c61bc4e6098299de8942af59e71d80d68fa1ca7398270d1dc3dc608f9f9",
		KeySecondFactor: "8f38fc4d4a0d49bb6a47e26d8fdd6b668f50a979c91e71d0aa42ba7ea7d179c9",
		KeyPasskey:      "85625ed5cf53fc767b4954f63926ab4fc63cafb3defc9fbcb4bdfb54664b45ff",
		KeyOIDCState:    "daa27c1679e443fd6c110154b143a9077f1e51361db4109e531501af20d4aa4f",
	} {
		if got := DeriveKey(secret, label); got != want {
			t.Errorf("%s: got %s, want %s", label, got, want)
		}
	}

	if got := DeriveKey("", KeyAtRest); got != "" {
		t.Errorf("no secret gave %q", got)
	}
}
