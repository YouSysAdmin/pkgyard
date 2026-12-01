// Package eventbus fans server activity out to in-process subscribers:
// the console's event stream and anything else that wants to know a package arrived or an index was published.
// In process only, so with several servers a stream shows what its own server saw.
package eventbus

import (
	"sync"
	"time"
)

// Event is one thing that happened.
type Event struct {
	Type   string    `json:"type"`
	At     time.Time `json:"at"`
	RepoID string    `json:"repo_id,omitempty"`

	// Repo names the repository, so a feed shows it without a lookup.
	Repo string `json:"repo,omitempty"`

	// ProjectID is the repository's project, which decides who receives the event.
	// Empty is for administrators looking at every project.
	ProjectID string `json:"project_id,omitempty"`

	// UserID makes an event about one account, which only that account and the administrators receive.
	UserID string `json:"user_id,omitempty"`

	Payload any `json:"payload,omitempty"`
}

// Bus delivers events to subscribers. A slow subscriber drops events rather than blocking the publisher,
// since a publisher is a request handler or the publisher and a UI stream must never stall one.
type Bus struct {
	mu    sync.RWMutex
	subs  map[int]chan Event
	next  int
	hooks []func(Event)
}

// OnPublish runs fn with every event before it goes to the subscribers, in the publisher's goroutine. What must not
// miss an event, as webhooks, hooks in here, a subscriber may drop one.
func (b *Bus) OnPublish(fn func(Event)) {
	b.mu.Lock()
	b.hooks = append(b.hooks, fn)
	b.mu.Unlock()
}

// New builds an empty bus.
func New() *Bus {
	return &Bus{subs: map[int]chan Event{}}
}

// Subscribe returns a channel of events and a function that ends the subscription.
func (b *Bus) Subscribe(buffer int) (<-chan Event, func()) {
	ch := make(chan Event, max(buffer, 1))
	b.mu.Lock()
	id := b.next
	b.next++
	b.subs[id] = ch
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
		b.mu.Unlock()
	}
}

// Publish delivers to every subscriber that has room.
func (b *Bus) Publish(e Event) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}

	b.mu.RLock()
	hooks := b.hooks
	b.mu.RUnlock()

	for _, fn := range hooks {
		fn(e)
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	for _, ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}
