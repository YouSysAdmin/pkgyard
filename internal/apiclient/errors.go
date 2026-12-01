package apiclient

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Kinds of refusal, matched with errors.Is against what Do returns. The status code and the request
// are on the APIError, for errors.As.
var (
	ErrBadRequest   = errors.New("bad request")
	ErrUnauthorized = errors.New("not signed in")
	ErrForbidden    = errors.New("not allowed")
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrRateLimited  = errors.New("too many requests")
	ErrServer       = errors.New("server error")
)

// APIError is a non-2xx answer: what the server said, and to which request.
type APIError struct {
	Status  int
	Method  string
	Path    string
	Message string
	Fields  []map[string]any

	// Code is what the server names a refusal by when a client may act on it, a conflict's exists.
	Code string

	// Body is the answer as it came, for a caller that reads more of it, the change a 428 asks to sign.
	Body []byte
}

// Error is what the server said, the refused fields' messages when it named any.
// The status and the request are in Detail.
func (e *APIError) Error() string {
	var parts []string
	for _, f := range e.Fields {
		if m, ok := f["message"].(string); ok {
			parts = append(parts, m)
		}
	}

	switch {
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case e.Message != "":
		return e.Message
	default:
		return strings.ToLower(http.StatusText(e.Status))
	}
}

// Detail is the status and the request, for a debug line.
func (e *APIError) Detail() string {
	return fmt.Sprintf("%d %s, %s %s", e.Status, http.StatusText(e.Status), e.Method, e.Path)
}

// Is matches the kind of refusal the status says.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrBadRequest:
		return e.Status == http.StatusBadRequest || e.Status == http.StatusUnprocessableEntity
	case ErrUnauthorized:
		return e.Status == http.StatusUnauthorized
	case ErrForbidden:
		return e.Status == http.StatusForbidden
	case ErrNotFound:
		return e.Status == http.StatusNotFound
	case ErrConflict:
		return e.Status == http.StatusConflict
	case ErrRateLimited:
		return e.Status == http.StatusTooManyRequests
	case ErrServer:
		return e.Status >= 500
	}

	return false
}
