package rpm

import (
	"bytes"
	"os"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// A signed package reads back as the same package with a signature, the signature covers its main header byte for
// byte, the other signature tags stay, and signing again replaces the signature rather than adding one.
func TestSignPackage(t *testing.T) {
	key, err := pgp.Generate("Repo", "repo@example.com", pgp.Ed25519)
	if err != nil {
		t.Fatal(err)
	}

	orig, err := os.ReadFile("../testdata/hello.rpm")
	if err != nil {
		t.Fatal(err)
	}

	before, _ := Format{}.Parse(bytes.NewReader(orig))
	if before.Fields[pkgformat.FieldSigned] != false {
		t.Fatal("the fixture is signed already")
	}

	var once, twice bytes.Buffer
	if err := (Format{}).SignPackage(bytes.NewReader(orig), &once, key); err != nil {
		t.Fatal(err)
	}

	if err := (Format{}).SignPackage(bytes.NewReader(once.Bytes()), &twice, key); err != nil {
		t.Fatal(err)
	}

	for name, data := range map[string][]byte{"once": once.Bytes(), "twice": twice.Bytes()} {
		m, err := Format{}.Parse(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if m.Name != before.Name || m.Version != before.Version || m.Fields[pkgformat.FieldSigned] != true {
			t.Fatalf("%s: %+v", name, m)
		}

		start, end := m.Fields["header_start"].(int64), m.Fields["header_end"].(int64)
		if !bytes.Equal(data[start:], orig[before.Fields["header_start"].(int64):]) {
			t.Errorf("%s: the header and payload changed", name)
		}

		want, _ := Format{}.ContentDigest(bytes.NewReader(orig))
		if got, err := (Format{}).ContentDigest(bytes.NewReader(data)); err != nil || got != want || want == "" {
			t.Errorf("%s: the content digest is %s, unsigned it is %s: %v", name, got, want, err)
		}

		sig, err := readSignature(data)
		if err != nil {
			t.Fatal(err)
		}

		raw, _ := sig.data(sig.entries[sigTagRSAHeader])
		if err := key.Verify(data[start:end], raw); err != nil {
			t.Errorf("%s: the signature does not cover the header: %v", name, err)
		}

		for _, tag := range []uint32{269, 273, 1000, 1004, 1007} {
			if _, ok := sig.entries[tag]; !ok {
				t.Errorf("%s: signature tag %d is gone", name, tag)
			}
		}
	}

	if once.Len() != twice.Len() {
		t.Errorf("signing again grew the file: %d, %d", once.Len(), twice.Len())
	}
}

func readSignature(data []byte) (*header, error) {
	return readHeader(bytes.NewReader(data[96:]))
}
