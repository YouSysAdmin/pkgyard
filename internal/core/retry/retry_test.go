package retry

import (
	"context"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	if !Sleep(context.Background(), time.Millisecond) {
		t.Fatal("a short sleep ended early")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if Sleep(ctx, time.Hour) {
		t.Fatal("a cancelled sleep waited")
	}
}

func TestBackoff(t *testing.T) {
	b := NewBackoff(time.Second, 5*time.Second)
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second} {
		if got := b.Next(); got != want {
			t.Fatalf("Next = %s, want %s", got, want)
		}
	}

	b.Reset()
	if b.Next() != time.Second {
		t.Fatal("Reset")
	}

	for range 100 {
		if d := Jitter(time.Second); d < time.Second/2 || d >= 3*time.Second/2 {
			t.Fatalf("Jitter = %s", d)
		}
	}
}
