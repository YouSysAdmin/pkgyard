// Package jsonnum keeps numbers as they were written across JSON: an integer stays an int64, a float stays a float64,
// 20.0 included. Plain JSON decodes every number into a float64, which turns 20 into 20.0 in a recipe and rounds an
// integer beyond 2^53, and encodes a whole float as 20, which reads back as an integer. Every place that carries
// attributes, facts or store values as JSON goes through these options, so PkgYard never changes a value on the way.
package jsonnum

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// Options decode a number into an interface as int64 when it is written as an integer that fits, as float64
// otherwise, and encode a float64 so it reads back as one.
// Invalid UTF-8 passes as encoding/json lets it, a fact read from a machine may hold some. Map keys are sorted,
// json/v2 otherwise writes them in random order and a refreshed page reshuffles facts and attributes.
var Options = json.JoinOptions(
	json.WithUnmarshalers(json.UnmarshalFromFunc(decodeAny)),
	json.WithMarshalers(json.MarshalToFunc(encodeFloat)),
	jsontext.AllowInvalidUTF8(true),
	json.Deterministic(true),
)

func decodeAny(dec *jsontext.Decoder, v *any) error {
	if dec.PeekKind() != '0' {
		return errors.ErrUnsupported
	}

	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}

	n, err := number(string(raw))
	if err != nil {
		return err
	}

	*v = n

	return nil
}

// Number is the value a JSON number literal stands for: int64 for an integer that fits, float64 otherwise.
func Number(raw string) any {
	n, _ := number(raw)

	return n
}

// number is Number refusing a literal no float64 holds, such as 1e999: it would decode to an infinity, which
// encodes to nothing.
func number(raw string) (any, error) {
	if !strings.ContainsAny(raw, ".eE") {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n, nil
		}
	}

	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return f, fmt.Errorf("number %s is out of range", raw)
	}

	return f, nil
}

func encodeFloat(enc *jsontext.Encoder, f float64) error {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return errors.ErrUnsupported
	}

	return enc.WriteValue(jsontext.Value(Float(f)))
}

// Float writes a float so it reads back as one: a whole number keeps ".0".
func Float(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}

	return s
}

// Marshal encodes v with Options and the extra options given.
func Marshal(v any, opts ...json.Options) ([]byte, error) {
	return json.Marshal(v, append([]json.Options{Options}, opts...)...)
}

// Unmarshal decodes data into v with Options and the extra options given.
func Unmarshal(data []byte, v any, opts ...json.Options) error {
	return json.Unmarshal(data, v, append([]json.Options{Options}, opts...)...)
}

// MarshalIndent is Marshal with two space indentation, for a file a person reads.
func MarshalIndent(v any, opts ...json.Options) ([]byte, error) {
	return Marshal(v, append(opts, jsontext.WithIndent("  "))...)
}

// ReadFile decodes the JSON file at path into a T. A decode error names the file and, when want is set, the shape
// the file should have.
func ReadFile[T any](path, want string) (T, error) {
	var v T
	data, err := os.ReadFile(path)
	if err != nil {
		return v, err
	}

	if err := Unmarshal(data, &v); err != nil {
		if want != "" {
			return v, fmt.Errorf("%s: want %s: %w", path, want, err)
		}

		return v, fmt.Errorf("%s: %w", path, err)
	}

	return v, nil
}
