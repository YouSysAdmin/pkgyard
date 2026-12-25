package text

import (
	"testing"
	"unicode/utf8"
)

func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"hello", 10, "hello"},
		{"hello", 3, "hel"},
		{"привіт", 3, "п"},
		{"привіт", 4, "пр"},
		{"a€", 2, "a"},
		{"abc", 0, ""},
		{"abc", -1, ""},
	} {
		got := Cut(c.in, c.n)
		if got != c.want || !utf8.ValidString(got) {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}

	if got := CutMark("привіт", 5, "..."); got != "пр..." {
		t.Errorf("CutMark = %q", got)
	}

	if got := CutMark("ok", 5, "..."); got != "ok" {
		t.Errorf("CutMark kept %q", got)
	}

	if Prefix("abcdef", 4) != "abcd" || Prefix("ab", 4) != "ab" {
		t.Error("Prefix")
	}
}

func TestStorable(t *testing.T) {
	for in, want := range map[string]string{"привіт": "привіт", "a\x00b": "ab", "a\xffb": "a\uFFFDb"} {
		if got := Storable(in); got != want {
			t.Errorf("Storable(%q) = %q, want %q", in, got, want)
		}
	}
}
