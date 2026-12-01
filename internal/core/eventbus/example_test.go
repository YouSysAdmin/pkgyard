package eventbus_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
)

func ExampleBus() {
	bus := eventbus.New()

	events, cancel := bus.Subscribe(8)
	defer cancel()

	bus.Publish(eventbus.Event{Type: "repo.published", Repo: "stable"})

	e := <-events
	fmt.Println(e.Type, e.Repo)
	// Output: repo.published stable
}
