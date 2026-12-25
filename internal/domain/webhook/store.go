package webhook

import (
	"context"
	"database/sql"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// Store persists webhooks and their deliveries.
type Store struct{ database.Base }

// NewStore binds the store to db.
func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }

const webhookSelect = `
SELECT
	w.id, w.project_id, p.name, COALESCE(w.repo_id::text, ''), COALESCE(r.name, ''), w.name, w.url, w.events, w.active, w.proxy,
	COALESCE(u.email, ''), w.created_at, COALESCE(d.state, ''), d.created_at
FROM webhooks w
JOIN projects p ON p.id = w.project_id
LEFT JOIN repos r ON r.id = w.repo_id
LEFT JOIN users u ON u.id = w.created_by
LEFT JOIN LATERAL (
	SELECT state, created_at FROM webhook_deliveries
	WHERE webhook_id = w.id
	ORDER BY created_at DESC
	LIMIT 1
) d ON true`

func scanWebhook(row database.Scanner) (*webhookmodel.Webhook, error) {
	w := &webhookmodel.Webhook{}
	if err := row.Scan(&w.ID, &w.ProjectID, &w.Project, &w.RepoID, &w.Repo, &w.Name, &w.URL, database.JSON(&w.Events), &w.Active, &w.Proxy,
		&w.CreatedBy, &w.CreatedAt, &w.LastState, database.Time(&w.LastAt)); err != nil {
		return nil, err
	}

	if w.Events == nil {
		w.Events = []string{}
	}

	return w, nil
}

// List returns a project's webhooks by name, every project's for an empty project.
func (s *Store) List(ctx context.Context, projectID string) ([]*webhookmodel.Webhook, error) {
	return database.List(ctx, s.Reader(true), scanWebhook, webhookSelect+`
		WHERE `+database.ProjectClause("w.project_id", false)+`
		ORDER BY p.name, w.name`,
		database.ProjectArgs(projectID)...)
}

// Find reads a webhook of the project by id or name.
func (s *Store) Find(ctx context.Context, projectID, ref string) (*webhookmodel.Webhook, error) {
	return database.One(s.QueryRow(ctx, webhookSelect+`
		WHERE w.project_id = ?
			AND (w.id::text = ? OR w.name = ?)
		LIMIT 1`,
		projectID, ref, ref), scanWebhook)
}

// Get reads a webhook by id with its sealed secret.
func (s *Store) Get(ctx context.Context, id string) (*webhookmodel.Webhook, string, error) {
	w, err := database.One(s.QueryRow(ctx, webhookSelect+` WHERE w.id = ?`, id), scanWebhook)
	if err != nil || w == nil {
		return nil, "", err
	}

	var sealed string
	if err := s.QueryRow(ctx, `SELECT secret FROM webhooks WHERE id = ?`, id).Scan(&sealed); err != nil {
		return nil, "", err
	}

	return w, sealed, nil
}

// Create stores a webhook.
func (s *Store) Create(ctx context.Context, w *webhookmodel.Webhook, sealed, userID string) error {
	if w.CreatedAt.IsZero() {
		w.CreatedAt = time.Now().UTC()
	}

	_, err := s.Exec(ctx, `
		INSERT INTO webhooks (id, project_id, repo_id, name, url, secret, events, active, proxy, created_by,
			created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.ProjectID, database.NullStr(w.RepoID), w.Name, w.URL, sealed, database.MustJSON(events(w.Events)),
		w.Active, w.Proxy, database.NullStr(userID), w.CreatedAt)

	return err
}

// Update writes what ch changes of a webhook and leaves the rest as the row has it now, so an edit of its name does
// not turn on one turned off meanwhile.
func (s *Store) Update(ctx context.Context, id string, ch store.WebhookChange) error {
	var named any
	if ch.Events != nil {
		named = database.MustJSON(events(*ch.Events))
	}

	var repoID string
	if ch.RepoID != nil {
		repoID = *ch.RepoID
	}

	_, err := s.Exec(ctx, `
		UPDATE webhooks
		SET name = COALESCE(?, name),
			url = COALESCE(?, url),
			events = COALESCE(?, events),
			repo_id = CASE WHEN ?::boolean THEN ?::uuid ELSE repo_id END,
			active = COALESCE(?, active),
			proxy = COALESCE(?, proxy),
			secret = COALESCE(NULLIF(?, ''), secret)
		WHERE id = ?`,
		ch.Name, ch.URL, named, ch.RepoID != nil, database.NullStr(repoID), ch.Active, ch.Proxy, ch.Sealed, id)

	return err
}

// Delete removes a webhook, its deliveries go with it.
func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.Exec(ctx, `DELETE FROM webhooks WHERE id = ?`, id)

	return err
}

// Enqueue stores deliveries due at once.
func (s *Store) Enqueue(ctx context.Context, deliveries []*webhookmodel.Delivery) error {
	if len(deliveries) == 0 {
		return nil
	}

	return s.InTx(ctx, func(tx *database.Tx) error {
		for _, d := range deliveries {
			if _, err := tx.Exec(ctx, `
				INSERT INTO webhook_deliveries (id, webhook_id, event_id, event, payload, state, next_attempt_at,
					created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				d.ID, d.WebhookID, d.EventID, d.Event, string(d.Payload), d.State, d.NextAttemptAt,
				d.CreatedAt); err != nil {
				return err
			}
		}

		return nil
	})
}

const deliveryColumns = `id, webhook_id, event_id, event, state, attempts, next_attempt_at, response_status,
	last_error, duration_ms, created_at, finished_at`

func scanDelivery(row database.Scanner) (*webhookmodel.Delivery, error) {
	d := &webhookmodel.Delivery{}
	err := row.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.Event, &d.State, &d.Attempts, &d.NextAttemptAt,
		&d.ResponseStatus, &d.LastError, &d.DurationMS, &d.CreatedAt, database.Time(&d.FinishedAt))

	return d, err
}

func scanDeliveryWithPayload(row database.Scanner) (*webhookmodel.Delivery, error) {
	d := &webhookmodel.Delivery{}
	err := row.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.Event, &d.State, &d.Attempts, &d.NextAttemptAt,
		&d.ResponseStatus, &d.LastError, &d.DurationMS, &d.CreatedAt, database.Time(&d.FinishedAt), &d.Payload)

	return d, err
}

// Claim takes due pending deliveries no server holds, oldest first, and counts the try it makes.
func (s *Store) Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]*webhookmodel.Delivery, error) {
	rows, err := s.Query(ctx, `
		UPDATE webhook_deliveries
		SET claimed_until = ?,
			attempts = attempts + 1
		WHERE id IN (
			SELECT id
			FROM webhook_deliveries
			WHERE state = 'pending'
				AND next_attempt_at <= ?
				AND (claimed_until IS NULL OR claimed_until < ?)
			ORDER BY next_attempt_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING `+deliveryColumns+`, payload, claimed_until`,
		now.Add(lease), now, now, limit)
	if err != nil {
		return nil, err
	}

	return database.Collect(rows, func(row database.Scanner) (*webhookmodel.Delivery, error) {
		d := &webhookmodel.Delivery{}
		err := row.Scan(&d.ID, &d.WebhookID, &d.EventID, &d.Event, &d.State, &d.Attempts, &d.NextAttemptAt,
			&d.ResponseStatus, &d.LastError, &d.DurationMS, &d.CreatedAt, database.Time(&d.FinishedAt), &d.Payload,
			&d.ClaimedUntil)

		return d, err
	})
}

// Finish records a try and frees the delivery, while the claim it was tried under is still the one held.
func (s *Store) Finish(ctx context.Context, d *webhookmodel.Delivery) error {
	_, err := s.Exec(ctx, `
		UPDATE webhook_deliveries
		SET state = ?,
			next_attempt_at = ?,
			response_status = ?,
			last_error = ?,
			duration_ms = ?,
			finished_at = ?,
			claimed_until = NULL
		WHERE id = ?
			AND claimed_until = ?`,
		d.State, d.NextAttemptAt, d.ResponseStatus, d.LastError, d.DurationMS, d.FinishedAt, d.ID, d.ClaimedUntil)

	return err
}

// Deliveries lists a webhook's newest deliveries.
func (s *Store) Deliveries(ctx context.Context, webhookID string, limit int) ([]*webhookmodel.Delivery, error) {
	return database.List(ctx, s.Reader(true), scanDelivery, `
		SELECT `+deliveryColumns+`
		FROM webhook_deliveries
		WHERE webhook_id = ?
		ORDER BY created_at DESC
		LIMIT ?`,
		webhookID, limit)
}

// Delivery reads one delivery of a webhook with its payload.
func (s *Store) Delivery(ctx context.Context, webhookID, id string) (*webhookmodel.Delivery, error) {
	return database.One(s.QueryRow(ctx, `
		SELECT `+deliveryColumns+`, payload
		FROM webhook_deliveries
		WHERE webhook_id = ?
			AND id::text = ?`,
		webhookID, id), scanDeliveryWithPayload)
}

// DeleteDeliveriesOlder removes finished deliveries made before cutoff, a pending one stays until it ends.
func (s *Store) DeleteDeliveriesOlder(ctx context.Context, cutoff time.Time) (int, error) {
	n, err := database.Affected(s.Exec(ctx, `
		DELETE FROM webhook_deliveries
		WHERE state <> 'pending'
			AND created_at < ?`,
		cutoff))

	return int(n), err
}

// events is the list stored, [] for every event and never null.
func events(list []string) []string {
	if list == nil {
		return []string{}
	}

	return list
}
