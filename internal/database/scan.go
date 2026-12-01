package database

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// NullStr returns nil for an empty string so it lands as SQL NULL.
func NullStr(s string) any {
	if s == "" {
		return nil
	}

	return s
}

// Str is the read half of NullStr: a scan target that turns NULL into "".
func Str(dst *string) any { return nullStrScanner{dst} }

type nullStrScanner struct{ dst *string }

func (n nullStrScanner) Scan(v any) error {
	switch t := v.(type) {
	case nil:
		*n.dst = ""
	case string:
		*n.dst = t
	case []byte:
		*n.dst = string(t)
	default:
		return fmt.Errorf("database.Str: cannot scan %T into a string", v)
	}

	return nil
}

// NullTime returns nil for a nil time, for nullable timestamp columns.
func NullTime(t *time.Time) any {
	if t == nil {
		return nil
	}

	return *t
}

// Time is the read half of NullTime.
func Time(dst **time.Time) any { return nullTimeScanner{dst} }

type nullTimeScanner struct{ dst **time.Time }

func (n nullTimeScanner) Scan(v any) error {
	switch t := v.(type) {
	case nil:
		*n.dst = nil
	case time.Time:
		u := t.UTC()
		*n.dst = &u
	default:
		return fmt.Errorf("database.Time: cannot scan %T into a time", v)
	}

	return nil
}

// storedJSONOptions: a nil slice is [] and a nil map is {}, never null, since the jsonb columns are NOT NULL with those
// defaults. Deterministic so two writes of the same map produce the same bytes.
var storedJSONOptions = json.JoinOptions(
	json.Deterministic(true),
	jsontext.AllowInvalidUTF8(true),
	jsonnum.Options,
)

// MustJSON marshals v for a jsonb column and panics on error, which means a programmer
// bug such as a func in a model field.
func MustJSON(v any) []byte {
	b, err := json.Marshal(v, storedJSONOptions)
	if err != nil {
		panic(fmt.Sprintf("database.MustJSON: %v (input: %#v)", err, v))
	}

	return noNULEscapes(b)
}

// noNULEscapes replaces each \u0000 escape of encoded JSON with U+FFFD: jsonb refuses it, and a command's output or a
// resource's error may carry a NUL byte. Escapes are read in pairs, so an escaped backslash before "u0000" stays.
func noNULEscapes(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u0000`)) {
		return b
	}

	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])

			continue
		}

		if bytes.HasPrefix(b[i:], []byte(`\u0000`)) {
			out = append(out, `\ufffd`...)
			i += 5

			continue
		}

		out = append(out, b[i], b[i+1])
		i++
	}

	return out
}

// Text is s as a text column takes it: Postgres refuses a NUL byte and invalid UTF-8, both of which a command's
// output may hold. Each becomes U+FFFD.
func Text(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", "\uFFFD"), "\uFFFD")
}

// JSON is a scan target that decodes a jsonb column into v. NULL and empty leave v untouched.
func JSON(v any) any { return jsonScanner{v} }

type jsonScanner struct{ v any }

func (j jsonScanner) Scan(src any) error {
	var raw []byte
	switch t := src.(type) {
	case nil:
		return nil
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		return fmt.Errorf("database.JSON: cannot scan %T", src)
	}

	if len(raw) == 0 {
		return nil
	}

	return json.Unmarshal(raw, j.v, jsonnum.Options)
}
