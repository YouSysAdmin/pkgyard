package window

import (
	"testing"
	"time"
)

func TestCounter(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New()
	c.now = func() time.Time { return now }
	for range 3 {
		c.Add("a")
	}

	if !c.Over("a", 3) || c.Over("a", 4) || c.Over("b", 1) || c.Over("a", 0) {
		t.Fatal("counts")
	}

	now = now.Add(time.Minute)
	if c.Over("a", 1) {
		t.Fatal("a new minute kept the count")
	}
}
