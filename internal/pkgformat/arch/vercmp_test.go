package arch

import "testing"

// Pairs from pacman's own vercmp tests.
func TestVerCmp(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.5.0", "1.5.0", 0}, {"1.5.1", "1.5.0", 1}, {"1.5.1", "1.5", 1},
		{"1.5.0-1", "1.5.0-1", 0}, {"1.5.0-1", "1.5.0-2", -1}, {"1.5.0-1", "1.5.1-1", -1}, {"1.5.0-2", "1.5.1-1", -1},
		{"1.5-1", "1.5", 0}, {"1.1-1", "1.1", 0}, {"1.0-1", "1.1", -1}, {"1.1-1", "1.0", 1},
		{"1.5b-1", "1.5-1", -1}, {"1.5b", "1.5", -1}, {"1.5b-1", "1.5", -1}, {"1.5b", "1.5.1", -1},
		{"1.0a", "1.0alpha", -1}, {"1.0alpha", "1.0b", -1}, {"1.0b", "1.0beta", -1}, {"1.0beta", "1.0rc", -1},
		{"1.0rc", "1.0", -1}, {"1.5.a", "1.5", 1}, {"1.5.b", "1.5.a", 1}, {"1.5.1", "1.5.b", 1},
		{"1.5.b-1", "1.5.b", 0}, {"1.5-1", "1.5.b", -1}, {"0:1.0", "1.0", 0}, {"1:1.0", "1.0", 1},
		{"1:1.0", "1:1.1", -1}, {"1:1.1", "2:1.0", -1}, {"1.0", "1.0.0", -1}, {"1.0.", "1.0", 1},
		// pacman knows no tilde, unlike rpm and dpkg: it is a separator and what follows makes the version newer.
		{"1:1.2.3~rc1-2", "1:1.2.3-2", 1}, {"1.2.3~rc1", "1.2.3", 1},
	} {
		if got := VerCmp(c.a, c.b); got != c.want {
			t.Errorf("vercmp(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}

		if got := VerCmp(c.b, c.a); got != -c.want {
			t.Errorf("vercmp(%s, %s) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}
