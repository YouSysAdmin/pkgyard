package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
)

func TestMessage(t *testing.T) {
	refused := &apiclient.APIError{Status: 400, Method: "POST", Path: "/api/v1/nodes/x/exec", Message: `parameter SERVICE: "ngidnx" is not one of nginx, sshd`}
	wrapped := fmt.Errorf("running: %w", refused)
	if !errors.Is(wrapped, apiclient.ErrBadRequest) || errors.Is(wrapped, apiclient.ErrNotFound) {
		t.Fatal("the kind of refusal does not match")
	}

	root := NewRoot()
	t.Setenv("PKGYARD_DEBUG", "")
	if got := Message(root, refused); got != `parameter SERVICE: "ngidnx" is not one of nginx, sshd` {
		t.Errorf("plain = %q", got)
	}

	if got := Message(root, &apiclient.APIError{Status: 401, Message: "authentication required"}); got != "authentication required, sign in with pkgyard login" {
		t.Errorf("unauthorized = %q", got)
	}

	t.Setenv("PKGYARD_DEBUG", "1")
	want := `parameter SERVICE: "ngidnx" is not one of nginx, sshd (400 Bad Request, POST /api/v1/nodes/x/exec)`
	if got := Message(root, refused); got != want {
		t.Errorf("debug = %q", got)
	}

	// The refused fields say more than the summary.
	fields := &apiclient.APIError{Status: 400, Message: "invalid", Fields: []map[string]any{{"message": "name is required"}}}
	if fields.Error() != "name is required" {
		t.Errorf("fields = %q", fields.Error())
	}
}
