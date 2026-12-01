// Package window counts events per key in fixed one minute windows, for limits that count something narrower than
// every request, refused credentials.
package window

import (
	"sync"
	"time"
)

// Counter counts events per key in the current minute.
type Counter struct {
	mu     sync.Mutex
	start  time.Time
	counts map[string]int
	now    func() time.Time
}

// New makes a counter.
func New() *Counter { return &Counter{counts: map[string]int{}, now: time.Now} }

// roll starts a new window when the minute is over, dropping every count.
func (c *Counter) roll() {
	if now := c.now(); now.Sub(c.start) >= time.Minute {
		c.start, c.counts = now, map[string]int{}
	}
}

// Add counts one event for key.
func (c *Counter) Add(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.roll()
	c.counts[key]++
}

// Over reports whether key has counted max events in this window, never for max 0.
func (c *Counter) Over(key string, max int) bool {
	if max <= 0 {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.roll()

	return c.counts[key] >= max
}
