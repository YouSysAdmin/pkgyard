package textdiff

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestUnifiedShowsTheChangedLine(t *testing.T) {
	got := Unified("f", []byte("a\nb\nc\nd\n"), []byte("a\nb\nx\nd\n"))
	want := "--- f\n+++ f\n@@ -1,4 +1,4 @@\n a\n b\n-c\n+x\n d\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// Lines far from the change keep their numbers once the common head is set aside.
func TestUnifiedNumbersAfterTheCommonHead(t *testing.T) {
	head := strings.Repeat("same\n", 100)
	got := Unified("f", []byte(head+"old\ntail\n"), []byte(head+"new\ntail\n"))
	if !strings.Contains(got, "@@ -98,5 +98,5 @@\n same\n same\n same\n-old\n+new\n tail\n") {
		t.Fatalf("got\n%s", got)
	}
}

// Two files of short lines under the byte cap must not build a table of lines times lines.
func TestUnifiedBoundsShortLines(t *testing.T) {
	n := (maxDiffBytes - 4) / 2
	a := []byte(strings.Repeat("q\n", n) + "w\n")
	b := []byte(strings.Repeat("q\n", n) + "ww\n")
	c := []byte(strings.Repeat("z\n", n))
	d := []byte(strings.Repeat("y\n", n))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()

	if got := Unified("f", a, b); !strings.Contains(got, "-w\n+ww\n") {
		t.Fatalf("one line changed at the end: %q", got)
	}

	if got := Unified("f", c, d); got != tooLarge {
		t.Fatalf("every line changed: %q", got)
	}

	runtime.ReadMemStats(&after)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 256<<20 {
		t.Fatalf("allocated %d MiB", alloc>>20)
	}

	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s", d)
	}
}

// A caller's budget below the table refuses the diff and fills nothing, within it the cells are reported.
func TestUnifiedWithinBudget(t *testing.T) {
	from, to := []byte("a\nb\nc\n"), []byte("a\nx\nc\n")
	if diff, cells, ok := UnifiedWithin("f", from, to, 3); ok || diff != "" || cells != 0 {
		t.Fatalf("over budget: %q %d %v", diff, cells, ok)
	}

	diff, cells, ok := UnifiedWithin("f", from, to, 4)
	if !ok || cells != 4 || !strings.Contains(diff, "-b\n+x\n") {
		t.Fatalf("within budget: %q %d %v", diff, cells, ok)
	}
}

// A final newline added or dropped is a change the diff shows, in the form diff and git print it.
func TestFinalNewline(t *testing.T) {
	got := Unified("f", []byte("a\n"), []byte("a"))
	if !strings.Contains(got, "-a\n+a\n\\ No newline at end of file") {
		t.Fatalf("diff = %q", got)
	}

	if same := Unified("f", []byte("a"), []byte("a")); strings.Contains(same, "@@") {
		t.Fatalf("equal texts gave a hunk: %q", same)
	}
}
