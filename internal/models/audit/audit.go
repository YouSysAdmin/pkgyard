// Package audit is one recorded write through the API: who made it, in which project, the method, path and status, and
// the body with secret-looking keys masked.
package audit

import "time"

// Entry is who did what, when, and how it ended. Summary is the sentence a person reads, Outcome is ok, refused,
// rejected or failed and Error the server's reason. Action, Method, Path and Detail are the request behind it,
// Detail the body with secret fields masked. ProjectID and Project are the project the request was made in, empty
// when none was named, Project the name at the time so a deleted project is still readable.
type Entry struct {
	ID         string         `json:"id"`
	At         time.Time      `json:"at"`
	UserID     string         `json:"user_id,omitempty"`
	UserEmail  string         `json:"user_email"`
	ProjectID  string         `json:"project_id,omitempty"`
	Project    string         `json:"project,omitempty"`
	Summary    string         `json:"summary"`
	Outcome    string         `json:"outcome"`
	Error      string         `json:"error,omitempty"`
	Action     string         `json:"action"`
	Method     string         `json:"method"`
	Path       string         `json:"path"`
	Target     string         `json:"target,omitempty"`
	Status     int            `json:"status"`
	RemoteAddr string         `json:"remote_addr,omitempty"`
	Detail     map[string]any `json:"detail"`
}
