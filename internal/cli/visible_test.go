package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":           "plain text",
		"a\tb\nc":              "a\tb\nc",
		"x\r y\x1b[K":          `x\r y\x1b[K`,
		"del\x7f":              `del\x7f`,
		"c1\u0085\u009b":       `c1\u0085\u009b`,
		"rlo\u202eabc\u2066":   "rlo<U+202E>abc<U+2066>",
		"zw\u200b\u200f\ufeff": "zw<U+200B><U+200F><U+FEFF>",
		"bad\xff":              `bad\xff`,
		"na\u00efve":           "na\u00efve",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}

	if got := visibleLine("a\nb\tc"); got != `a\nb\tc` {
		t.Errorf("visibleLine = %q", got)
	}

	if hidden("#!/bin/sh\n\tdf -h\n") || !hidden("ls\x1b[2K") || !hidden("ls \u202e") {
		t.Error("hidden")
	}
}

// An approval whose command or script hides text from a terminal is printed escaped, so what is read is what is
// signed. A bidi control, which reorders the text read, refuses the signature.
// Server text reaches a table escaped: a cell cannot redraw the rows around it.
func TestTableIsPrintedVisible(t *testing.T) {
	var out bytes.Buffer
	table(&out, []string{"NAME", "DESCRIPTION"}, [][]string{{"web", "x\x1b[1A\x1b[2K\rdb  forged"}})
	if got := out.String(); strings.ContainsAny(got, "\x1b\r") || !strings.Contains(got, `\x1b[1A`) {
		t.Fatalf("a table cell: %q", got)
	}
}
