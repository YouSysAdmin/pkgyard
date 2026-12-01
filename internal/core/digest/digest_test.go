package digest

import (
	"strings"
	"testing"
)

const abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func TestDigest(t *testing.T) {
	if Hex([]byte("abc")) != abc {
		t.Fatal("Hex")
	}

	if h, n, err := Reader(strings.NewReader("abc")); h != abc || n != 3 || err != nil {
		t.Fatalf("Reader = %s %d %v", h, n, err)
	}

	if !Valid(abc) || Valid(strings.ToUpper(abc)) || Valid(abc[:63]) || Valid("") {
		t.Fatal("Valid")
	}

	for in, want := range map[string]string{
		" SHA256:BA78 ": "ba78",
		"sha256:ba:78":  "ba78",
		"BA78":          "ba78",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q", in, got)
		}
	}
}
