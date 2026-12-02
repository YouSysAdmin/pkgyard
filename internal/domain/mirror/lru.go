package mirror

import "sync"

// lru keeps the last few results by key, made once, the oldest dropped past size entries or, with a weigh, past
// maxWeight in all. A result heavier than maxWeight alone is answered but not kept.
type lru[V any] struct {
	mu        sync.Mutex
	size      int
	weigh     func(V) int64
	maxWeight int64
	weight    int64
	order     []string
	items     map[string]V
	building  map[string]*pending[V]
}

// pending is a result being built, waited for by the other clients asking for the same key.
type pending[V any] struct {
	done chan struct{}
	out  V
	err  error
}

func newLRU[V any](size int) *lru[V] {
	return &lru[V]{size: size, items: map[string]V{}, building: map[string]*pending[V]{}}
}

// newWeighedLRU is an lru bounded by the weight of what it keeps as well.
func newWeighedLRU[V any](size int, maxWeight int64, weigh func(V) int64) *lru[V] {
	l := newLRU[V](size)
	l.weigh, l.maxWeight = weigh, maxWeight

	return l
}

// do answers what build made for key, built once however many clients ask at the same time.
func (l *lru[V]) do(key string, build func() (V, error)) (V, error) {
	l.mu.Lock()
	if out, ok := l.items[key]; ok {
		l.mu.Unlock()

		return out, nil
	}

	if b, ok := l.building[key]; ok {
		l.mu.Unlock()
		<-b.done

		return b.out, b.err
	}

	b := &pending[V]{done: make(chan struct{})}
	l.building[key] = b
	l.mu.Unlock()

	b.out, b.err = build()

	l.mu.Lock()
	delete(l.building, key)
	if b.err == nil {
		l.keep(key, b.out)
	}

	l.mu.Unlock()
	close(b.done)

	return b.out, b.err
}

// keep adds a result, dropping the oldest past the bounds. Called with mu held.
func (l *lru[V]) keep(key string, v V) {
	var w int64
	if l.weigh != nil {
		if w = l.weigh(v); w > l.maxWeight {
			return
		}
	}

	if old, seen := l.items[key]; seen {
		if l.weigh != nil {
			l.weight -= l.weigh(old)
		}
	} else {
		l.order = append(l.order, key)
	}

	l.items[key] = v
	l.weight += w
	for len(l.order) > 0 && (len(l.order) > l.size || (l.weigh != nil && l.weight > l.maxWeight)) {
		oldest := l.order[0]
		l.order = l.order[1:]
		if l.weigh != nil {
			l.weight -= l.weigh(l.items[oldest])
		}

		delete(l.items, oldest)
	}
}
