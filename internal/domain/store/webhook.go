package store

import (
	"context"
	"time"

	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// WebhookChange is what an update changes of a webhook, nil for what stays as it is. RepoID "" is every repository,
// Sealed a new sealed secret, "" to keep the one it has.
type WebhookChange struct {
	Name, URL, RepoID, Proxy *string
	Events                   *[]string
	Active                   *bool
	Sealed                   string
}

// WebhookStore persists the projects' webhooks and the queue and history of their deliveries.
type WebhookStore interface {
	// List returns a project's webhooks by name, each with its newest delivery's state, every project's for an empty
	// project.
	List(ctx context.Context, projectID string) ([]*webhookmodel.Webhook, error)

	// Find reads a webhook of the project by id or name, (nil, nil) when missing.
	Find(ctx context.Context, projectID, ref string) (*webhookmodel.Webhook, error)

	// Get reads a webhook by id with its sealed secret, (nil, "", nil) when missing.
	Get(ctx context.Context, id string) (*webhookmodel.Webhook, string, error)

	// Create stores a webhook with its sealed secret, made by the account userID, empty for none.
	Create(ctx context.Context, w *webhookmodel.Webhook, sealed, userID string) error

	// Update writes what ch changes and nothing else, so a change made meanwhile is not undone.
	Update(ctx context.Context, id string, ch WebhookChange) error

	// Delete removes a webhook with its deliveries.
	Delete(ctx context.Context, id string) error

	// Enqueue stores deliveries to be tried at once.
	Enqueue(ctx context.Context, deliveries []*webhookmodel.Delivery) error

	// Claim takes up to limit pending deliveries due by now that no server holds, holding them for lease. Each claim
	// counts as a try, so the bound on tries holds even when Finish is never recorded.
	Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]*webhookmodel.Delivery, error)

	// Finish records a try: its outcome, the next try when it stays pending, and frees the delivery. A delivery
	// whose lease was taken over by another claim is left as it is.
	Finish(ctx context.Context, d *webhookmodel.Delivery) error

	// Deliveries lists a webhook's newest deliveries, without their payloads.
	Deliveries(ctx context.Context, webhookID string, limit int) ([]*webhookmodel.Delivery, error)

	// Delivery reads one delivery of a webhook with its payload, (nil, nil) when missing.
	Delivery(ctx context.Context, webhookID, id string) (*webhookmodel.Delivery, error)

	// DeleteDeliveriesOlder removes the finished deliveries made before cutoff.
	DeleteDeliveriesOlder(ctx context.Context, cutoff time.Time) (int, error)
}
