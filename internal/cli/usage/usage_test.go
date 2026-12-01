package usage

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Second:        "10s",
		90 * time.Second:        "1m30s",
		30 * time.Minute:        "30m",
		2160 * time.Hour:        "2160h",
		90 * time.Minute:        "1h30m",
		1500 * time.Millisecond: "1.5s",
	} {
		if got := ShortDuration(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// A parent command prints its help and refuses an argument as a usage error, exit 2.
func TestParent(t *testing.T) {
	cmd := Parent("thing", "Manage things")
	var b strings.Builder
	cmd.SetOut(&b)
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil || !strings.Contains(b.String(), "Manage things") {
		t.Fatalf("help: %v\n%s", err, b.String())
	}

	cmd.SetArgs([]string{"stray"})
	err := cmd.Execute()
	var usageErr *Error
	if !errors.As(err, &usageErr) || ExitCode(err) != 2 {
		t.Fatalf("stray argument: %v, exit %d", err, ExitCode(err))
	}
}
