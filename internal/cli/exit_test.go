package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// A pipeline branches on the exit status, so each kind of failure keeps its own.
func TestExitCode(t *testing.T) {
	for want, err := range map[int]error{
		0: nil,
		1: errors.New("network"),
		2: usage.Errorf("bad flag"),
		3: fmt.Errorf("x.deb: %w", &apiclient.APIError{Status: 409, Code: "exists"}),
		4: &apiclient.APIError{Status: 401},
		5: fmt.Errorf("%w: bookworm failed", ErrPublish),
	} {
		if got := ExitCode(err); got != want {
			t.Errorf("%v: exit %d, want %d", err, got, want)
		}
	}

	if got := ExitCode(&apiclient.APIError{Status: 403}); got != ExitDenied {
		t.Errorf("403: exit %d", got)
	}
}
