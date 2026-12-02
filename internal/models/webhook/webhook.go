// Package webhook is an endpoint a project's events are posted to, and each delivery to it, as they are stored.
package webhook

import (
	"slices"
	"time"
)

// SecretPrefix starts every webhook secret, so one is told apart when it turns up somewhere.
const SecretPrefix = "pkgyard_whsec_"

// The events a webhook is told of. Ping is sent when one is tried from the console or the CLI, whatever it takes.
const (
	PackageUploaded   = "package.uploaded"
	PackageDeleted    = "package.deleted"
	RepoPublished     = "repo.published"
	RepoPublishFailed = "repo.publish_failed"
	RepoCreated       = "repo.created"
	RepoChanged       = "repo.changed"
	RepoDeleted       = "repo.deleted"
	Ping              = "ping"
)

// Events are those a webhook may name, in the order the console lists them.
var Events = []string{PackageUploaded, PackageDeleted, RepoPublished, RepoPublishFailed, RepoCreated, RepoChanged,
	RepoDeleted}

// MaxAttempts is how many times a delivery is tried before it is failed.
const MaxAttempts = 8

// Webhook is an endpoint of a project. RepoID empty takes every repository's events, Events empty every event.
// Repo, CreatedBy (an email) and the last delivery's state come from joins.
type Webhook struct {
	ID        string   `json:"id"`
	ProjectID string   `json:"project_id"`
	Project   string   `json:"project"`
	RepoID    string   `json:"repo_id,omitempty"`
	Repo      string   `json:"repo,omitempty"`
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	Active    bool     `json:"active"`

	// Proxy is the proxy of outbound.proxies deliveries go through, empty for none.
	Proxy     string    `json:"proxy"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`

	// LastState and LastAt are the newest delivery's, empty before the first.
	LastState State      `json:"last_state,omitempty"`
	LastAt    *time.Time `json:"last_at,omitempty"`
}

// Wants reports whether the webhook is told of an event of a repository, empty for one of no repository.
func (w *Webhook) Wants(event, repoID string) bool {
	if !w.Active {
		return false
	}

	if w.RepoID != "" && w.RepoID != repoID {
		return false
	}

	return len(w.Events) == 0 || slices.Contains(w.Events, event)
}

// State is where a delivery is.
type State string

// The delivery states.
const (
	Pending   State = "pending"
	Delivered State = "delivered"
	Failed    State = "failed"
)

// Delivery is one event posted to one webhook. EventID is the event's, the same in a delivery made again, so a
// receiver tells a repeat. The response fields are the last try's.
type Delivery struct {
	ID             string     `json:"id"`
	WebhookID      string     `json:"webhook_id"`
	EventID        string     `json:"event_id"`
	Event          string     `json:"event"`
	Payload        []byte     `json:"-"`
	State          State      `json:"state"`
	Attempts       int        `json:"attempts"`
	NextAttemptAt  time.Time  `json:"next_attempt_at"`
	ResponseStatus int        `json:"response_status"`
	LastError      string     `json:"last_error"`
	DurationMS     int        `json:"duration_ms"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`

	// ClaimedUntil is the lease a worker holds the delivery under, set by a claim.
	ClaimedUntil time.Time `json:"-"`
}
