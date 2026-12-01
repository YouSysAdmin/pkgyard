package formats

import (
	"bytes"
	"os"
	"testing"
)

// An uploaded file is anyone's bytes: a parser answers it or refuses it, it never panics or hangs.
func FuzzParse(f *testing.F) {
	for _, file := range []string{"hello.deb", "hello.rpm", "hello.pkg.tar.zst", "hello.apk", "hello-signed.apk"} {
		data, err := os.ReadFile("../testdata/" + file)
		if err != nil {
			f.Fatal(err)
		}

		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, name := range Names() {
			format, _ := Get(name)
			_, _ = format.Parse(bytes.NewReader(data))
		}
	})
}
