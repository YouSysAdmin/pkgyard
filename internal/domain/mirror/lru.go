package mirror

import "sync"

// lru keeps the last few results by key, made once, the oldest dropped past size.
type lru[V any] struct {
	mu    sync.Mutex
	size  int
	order []string
	items map[string]V
}

func newLRU[V any](size int) *lru[V] { return &lru[V]{size: size, items: map[string]V{}} }

// do answers what build made for key, once. Two clients asking at the same time may both build it.
func (l *lru[V]) do(key string, build func() (V, error)) (V, error) {
	l.mu.Lock()
	out, ok := l.items[key]
	l.mu.Unlock()
	if ok {
		return out, nil
	}

	out, err := build()
	if err != nil {
		var zero V

		return zero, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, seen := l.items[key]; !seen {
		l.order = append(l.order, key)
		if len(l.order) > l.size {
			delete(l.items, l.order[0])
			l.order = l.order[1:]
		}
	}

	l.items[key] = out

	return out, nil
}
