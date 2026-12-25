// Package text cuts strings to a byte budget without splitting a character, so a cut value still stores and prints
// as UTF-8.
package text

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// Truncated is the line a cut command output ends with.
const Truncated = "\n... output truncated ...\n"

// Cut is s at most n bytes long, ending on a character boundary.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}

	n = max(n, 0)

	// A character is at most utf8.UTFMax bytes, bytes that are not text are cut where they are.
	for i := n; i > 0 && i > n-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			return s[:i]
		}
	}

	return s[:n]
}

// Storable is s as a Postgres text column takes it: valid UTF-8 without NUL, which it refuses.
func Storable(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

// CutMark is Cut with mark added when something was cut, mark not counted in n.
func CutMark(s string, n int, mark string) string {
	if len(s) <= n {
		return s
	}

	return Cut(s, n) + mark
}

// Prefix is the first n bytes of an id or a hash, all of it when shorter.
func Prefix(s string, n int) string {
	return s[:min(max(n, 0), len(s))]
}

// ShortHash is a hash as logs and the CLI print it, 12 characters.
func ShortHash(h string) string { return Prefix(h, 12) }

// ShortID is an id as messages name it, 8 characters.
func ShortID(id string) string { return Prefix(id, 8) }

// ShortDuration writes 24h0m0s as 24h and 30m0s as 30m, and leaves 10s.
func ShortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}

	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}

	return s
}

// RedactDSN is a connection URL safe to log and to show: the password replaced with xxxxx, in the userinfo and in
// any query parameter whose name holds "pass" (password, sslpassword). Empty stays empty. A key=value connection
// string is hidden whole: its grammar allows spaces around = and quoted values, nothing inside it is masked reliably.
func RedactDSN(dsn string) string {
	if dsn == "" {
		return ""
	}

	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		return "(redacted dsn)"
	}

	params := strings.Split(u.RawQuery, "&")
	for i, p := range params {
		k, _, ok := strings.Cut(p, "=")
		if name, err := url.QueryUnescape(k); ok && (err != nil || strings.Contains(strings.ToLower(name), "pass")) {
			params[i] = k + "=xxxxx"
		}
	}

	u.RawQuery = strings.Join(params, "&")

	return u.Redacted()
}

// RedactNamed is a name=url entry with the URL's password replaced, as RedactDSN does.
func RedactNamed(entry string) string {
	name, raw, ok := strings.Cut(entry, "=")
	if !ok {
		return RedactDSN(entry)
	}

	return name + "=" + RedactDSN(raw)
}

// Bytes writes a size in the largest unit that keeps it above one.
func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
