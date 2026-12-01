package jsonnum

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A value makes the round trip unchanged: an integer stays one, beyond 2^53 too, a whole float stays a float.
func TestRoundTrip(t *testing.T) {
	in := map[string]any{
		"i": int64(20), "f": 20.0, "h": 2.5, "big": int64(9007199254740993), "e": 1e21, "neg": int64(-3),
		"list": []any{int64(1), "a", 2.0}, "nested": map[string]any{"pool": int64(20), "ratio": 1.0},
		"t": true, "n": nil, "s": "20",
	}

	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}

	var out any
	if err := Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(out, in) {
		t.Errorf("round trip\n got %#v\nwant %#v\njson %s", out, in, b)
	}
}

// A number written by someone else keeps its literal kind: 20 an integer, 20.0 and 2e1 floats.
func TestLiterals(t *testing.T) {
	var out map[string]any
	if err := Unmarshal([]byte(`{"a": 20, "b": 20.0, "c": 2e1, "d": 18446744073709551616}`), &out); err != nil {
		t.Fatal(err)
	}

	want := map[string]any{"a": int64(20), "b": 20.0, "c": 20.0, "d": 18446744073709551616.0}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("got %#v", out)
	}
}

// A map is written with its keys sorted, the same bytes every time.
func TestSortedKeys(t *testing.T) {
	in := map[string]any{}
	for i := range 50 {
		in[fmt.Sprintf("k%02d", i)] = int64(i)
	}

	first, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}

	keys := strings.Split(strings.Trim(string(first), "{}"), ",")
	if !slices.IsSorted(keys) {
		t.Errorf("keys not sorted: %s", first)
	}

	for range 10 {
		b, err := Marshal(in)
		if err != nil {
			t.Fatal(err)
		}

		if string(b) != string(first) {
			t.Fatalf("output changed\n%s\n%s", first, b)
		}
	}
}

// A literal past what a float64 holds is refused, it would decode to an infinity that encodes to nothing.
func TestOutOfRangeRefused(t *testing.T) {
	for _, raw := range []string{`{"x":1e999}`, `[-1e999]`, `1e400`} {
		var out any
		if err := Unmarshal([]byte(raw), &out); err == nil {
			t.Errorf("%s decoded to %v", raw, out)
		}
	}
}
