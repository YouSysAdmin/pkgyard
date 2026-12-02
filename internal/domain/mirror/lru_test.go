package mirror

import (
	"sync"
	"sync/atomic"
	"testing"
)

// A weighed lru drops the oldest past its weight and keeps nothing heavier than it.
func TestLRUWeight(t *testing.T) {
	l := newWeighedLRU(10, 100, weighBytes)
	for _, k := range []string{"a", "b", "c"} {
		_, _ = l.do(k, func() ([]byte, error) { return make([]byte, 40), nil })
	}

	if _, ok := l.items["a"]; ok || len(l.items) != 2 || l.weight != 80 {
		t.Errorf("past the weight: %d items, %d bytes", len(l.items), l.weight)
	}

	out, err := l.do("big", func() ([]byte, error) { return make([]byte, 101), nil })
	if err != nil || len(out) != 101 || len(l.items) != 2 || l.weight != 80 {
		t.Errorf("heavier than the bound: kept %d items, %d bytes", len(l.items), l.weight)
	}
}

// Clients asking at the same time wait for one build.
func TestLRUBuildsOnce(t *testing.T) {
	l := newLRU[int](4)
	var builds atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			v, _ := l.do("k", func() (int, error) {
				builds.Add(1)
				<-release

				return 7, nil
			})
			if v != 7 {
				t.Errorf("got %d", v)
			}
		})
	}

	for {
		l.mu.Lock()
		_, started := l.building["k"]
		l.mu.Unlock()
		if started {
			break
		}
	}

	close(release)
	wg.Wait()
	if n := builds.Load(); n != 1 {
		t.Errorf("built %d times", n)
	}
}
