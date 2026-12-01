package gem

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	f, err := os.Open("testdata/hello-pkgyard-1.2.3.gem")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	s, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}

	if s.Name != "hello-pkgyard" || s.Version != "1.2.3" || s.Platform != "ruby" || s.File() != "hello-pkgyard-1.2.3.gem" ||
		s.Summary != "A gem for the pkgyard tests." {
		t.Errorf("spec = %+v", s)
	}

	// The runtime dependency alone, its two requirements, and the Ruby it wants.
	if len(s.Deps) != 1 || s.Deps[0].Name != "rack" || !slices.Equal(s.Deps[0].Requirements, []string{">= 2.0", "< 4"}) ||
		!slices.Equal(s.RequiredRuby, []string{">= 3.0"}) {
		t.Errorf("deps = %+v, ruby %v", s.Deps, s.RequiredRuby)
	}

	if _, err := Parse(strings.NewReader("not a tar")); !errors.Is(err, ErrNotGem) {
		t.Errorf("text: %v", err)
	}
}
