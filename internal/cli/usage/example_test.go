package usage_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// A caller's mistake exits 2, drift found by a check 3, any other failure 1.
func ExampleExitCode() {
	fmt.Println(usage.ExitCode(nil))
	fmt.Println(usage.ExitCode(errors.New("connection refused")))
	fmt.Println(usage.ExitCode(usage.Errorf("unknown node %q", "web-9")))
	// Output:
	// 0
	// 1
	// 2
}

func ExampleShortDuration() {
	for _, d := range []time.Duration{24 * time.Hour, 30 * time.Minute, 10 * time.Second} {
		fmt.Println(usage.ShortDuration(d))
	}
	// Output:
	// 24h
	// 30m
	// 10s
}
