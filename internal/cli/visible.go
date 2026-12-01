package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// visible makes text the server answers safe to print on a terminal, so what an operator reads is what was hashed.
// Control characters other than newline and tab become escapes (\x1b, \r, \u0085), invisible format characters such
// as bidi controls and zero width spaces a marker (<U+202E>), a byte that is not UTF-8 an escape.
func visible(s string) string { return escapeText(s, false) }

// visibleLine is visible for text printed on one line or in a table cell, where a newline or a tab would forge a
// line or a column, so those are escaped too.
func visibleLine(s string) string { return escapeText(s, true) }

// printLine is Fprintf for a line of server text: every string argument goes through visibleLine, so a name or a
// description shows its control characters instead of sending them to the terminal.
func printLine(w io.Writer, format string, args ...any) {
	for i, a := range args {
		if s, ok := a.(string); ok {
			args[i] = visibleLine(s)
		}
	}

	_, _ = fmt.Fprintf(w, format, args...)
}

// hidden reports text a terminal would not show as it is, newline and tab apart.
func hidden(s string) bool { return visible(s) != s }

func escapeText(s string, oneLine bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			_, _ = fmt.Fprintf(&b, `\x%02x`, s[i])
		case (r == '\n' || r == '\t') && !oneLine:
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			_, _ = fmt.Fprintf(&b, `\x%02x`, r)
		case r >= 0x80 && r <= 0x9f:
			_, _ = fmt.Fprintf(&b, `\u%04x`, r)
		case unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			_, _ = fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteString(s[i : i+size])
		}

		i += size
	}

	return b.String()
}
