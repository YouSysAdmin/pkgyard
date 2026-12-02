// Package retry is waiting between attempts: a sleep that ends with its context and a doubling backoff.
package retry

import (
	"context"
	"math/rand/v2"
	"time"
)

// Sleep waits d, false when ctx ended first.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Do calls fn up to attempts times while it asks for another, waiting base before the second call and twice the
// wait before each one after. The error is fn's last, or ctx's when it ended during a wait.
func Do(ctx context.Context, attempts int, base time.Duration, fn func() (again bool, err error)) error {
	var err error
	for i := range attempts {
		if i > 0 && !Sleep(ctx, base<<(i-1)) {
			return ctx.Err()
		}

		var again bool
		again, err = fn()
		if !again {
			return err
		}
	}

	return err
}

// Every calls fn each d until ctx ends, the first time after d.
func Every(ctx context.Context, d time.Duration, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

// Backoff doubles a wait from its minimum up to its maximum, back to the minimum after Reset.
type Backoff struct {
	cur, min, max time.Duration
}

// NewBackoff starts at lo and doubles up to hi.
func NewBackoff(lo, hi time.Duration) *Backoff { return &Backoff{cur: lo, min: lo, max: hi} }

// Next is the wait to take now, the one after it doubled.
func (b *Backoff) Next() time.Duration {
	d := b.cur
	b.cur = min(b.cur*2, b.max)

	return d
}

// Reset starts again from the minimum.
func (b *Backoff) Reset() { b.cur = b.min }

// Jitter is d spread over d/2 to 3d/2, so many machines waiting the same time do not come back together.
func Jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}

	return d/2 + time.Duration(rand.Int64N(int64(d)))
}
