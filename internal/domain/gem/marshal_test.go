package gem

import (
	"bytes"
	"compress/zlib"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestQuickSpec has Ruby load the specification the way gem install does, Gem::SafeMarshal over the inflated file,
// a native platform too. Skipped without ruby.
func TestQuickSpec(t *testing.T) {
	f, err := os.Open("testdata/hello-pkgyard-1.3.0.gem")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	s, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}

	native := *s
	native.Platform = "x86_64-linux"
	native.Email = []string{"a@example.com", "b@example.com"}
	native.Metadata = map[string]string{"source_code_uri": "https://example.com/src"}

	rz, err := quickSpec(s)
	if err != nil {
		t.Fatal(err)
	}

	z, err := zlib.NewReader(bytes.NewReader(rz))
	if err != nil {
		t.Fatal(err)
	}

	raw, err := io.ReadAll(z)
	if err != nil || !bytes.HasPrefix(raw, []byte("\x04\x08u:\x17Gem::Specification")) {
		t.Fatalf("inflated %q, %v", raw, err)
	}

	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Skip("no ruby to load the specification with")
	}

	// A shim that finds no Ruby to run, rbenv's without its version, is no Ruby either.
	if out, err := exec.Command(ruby, "-e", "exit").CombinedOutput(); err != nil {
		t.Skipf("ruby does not run: %s", out)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ruby.rz"), rz, 0o600); err != nil {
		t.Fatal(err)
	}

	nrz, err := quickSpec(&native)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "native.rz"), nrz, 0o600); err != nil {
		t.Fatal(err)
	}

	script := `
Gem.load_safe_marshal
ARGV.each do |path|
  s = Gem::SafeMarshal.safe_load(Gem::Util.inflate(File.binread(path)))
  deps = s.dependencies.map { |d| "#{d.name} #{d.type} #{d.requirement}" }.join(",")
  puts [s.full_name, s.platform.to_s, s.summary, deps, s.required_ruby_version.to_s, s.authors.join(","),
    Array(s.email).join(","), s.licenses.join(","), s.metadata.to_a.flatten.join("="),
    Gem::Platform.match_spec?(s) || s.platform.to_s != "ruby"].join("|")
end`
	out, err := exec.Command(ruby, "-e", script, filepath.Join(dir, "ruby.rz"), filepath.Join(dir, "native.rz")).
		CombinedOutput()
	if err != nil {
		t.Fatalf("ruby: %v\n%s", err, out)
	}

	want := []string{
		"hello-pkgyard-1.3.0|ruby|A gem for the pkgyard tests.|rack runtime >= 2.0, < 4|>= 3.0|Pkgyard Tests||MIT||true",
		"hello-pkgyard-1.3.0-x86_64-linux|x86_64-linux|A gem for the pkgyard tests.|rack runtime >= 2.0, < 4|>= 3.0|" +
			"Pkgyard Tests|a@example.com,b@example.com|MIT|source_code_uri=https://example.com/src|true",
	}
	if got := strings.Split(strings.TrimSpace(string(out)), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("ruby read\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
