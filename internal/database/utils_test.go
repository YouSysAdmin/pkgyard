package database

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// A NUL byte in a stored value is refused by Postgres, a command's output may hold one.
func TestStoredValuesCarryNoNUL(t *testing.T) {
	got := string(MustJSON(map[string]any{"a": "x\x00y", "b": `\u0000 written out`}))
	if want := "{\"a\":\"x\\ufffdy\",\"b\":\"\\\\u0000 written out\"}"; got != want {
		t.Fatalf("json = %s, want %s", got, want)
	}

	if got := Text("a\x00b\xffc"); got != "a\uFFFDb\uFFFDc" {
		t.Fatalf("text = %q", got)
	}
}

// A delete another row forbids is in use whichever of the two codes Postgres names it by, wrapped or not.
func TestInUse(t *testing.T) {
	for code, want := range map[string]bool{"23503": true, "23001": true, "23505": false, "22P02": false} {
		err := fmt.Errorf("deleting: %w", &pgconn.PgError{Code: code})
		if got := InUse(err); got != want {
			t.Errorf("InUse(%s) = %v, want %v", code, got, want)
		}
	}

	if InUse(nil) || InUse(fmt.Errorf("plain")) {
		t.Error("an error that is not Postgres's counts as in use")
	}
}
