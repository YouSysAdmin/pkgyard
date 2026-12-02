// Package webhook posts a project's events to the endpoints it names: what was uploaded, deleted and published.
// An event becomes a delivery per webhook that wants it on the server that saw it, a delivery worker on every
// server posts the due ones, signed with the webhook's secret, and tries a failed one again later.
package webhook

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/safehttp"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// The headers a delivery carries: the event, the delivery's id, and the body's HMAC-SHA256 with the secret.
const (
	HeaderEvent     = "X-Pkgyard-Event"
	HeaderDelivery  = "X-Pkgyard-Delivery"
	HeaderSignature = "X-Pkgyard-Signature-256"
)

// How the worker paces itself: it looks every interval without being woken, takes batch deliveries at a time, posts
// parallel of them at once.
const (
	interval = 5 * time.Second
	batch    = 20
	parallel = 4
)

// Handler serves the webhook routes.
type Handler struct {
	Runtime    *env.Runtime
	Dispatcher *Dispatcher
}

// Ref names a project or a repository in a payload.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Payload is the body of every delivery. ID is the event's, the same when a delivery is made again. Data is the
// event's own: the package, the dist, why a publish failed.
type Payload struct {
	ID      string    `json:"id"`
	Event   string    `json:"event"`
	At      time.Time `json:"at"`
	Project Ref       `json:"project"`
	Repo    *Ref      `json:"repo,omitempty"`
	Data    any       `json:"data"`
}

// Sign is the signature header's value for a body: sha256= and the hex HMAC-SHA256 of the body with the secret.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Dispatcher posts the due deliveries. Every server runs one, a delivery is claimed by one of them.
type Dispatcher struct {
	rt      *env.Runtime
	clients *safehttp.Pool
	wake    chan struct{}
}

// New builds a dispatcher and hooks it on the runtime's events, so every event a webhook wants is queued.
func New(rt *env.Runtime) *Dispatcher {
	proxies, _ := rt.Config.Outbound.NamedProxies()
	d := &Dispatcher{rt: rt, clients: safehttp.NewPool(safehttp.Options{Timeout: rt.Config.Webhooks.Timeout,
		AllowPrivate: rt.Config.Webhooks.AllowPrivate},
		proxies), wake: make(chan struct{}, 1)}
	if rt.Events != nil {
		rt.Events.OnPublish(d.enqueue)
	}

	return d
}

// Dispatch is the runtime's dispatcher, built and hooked on its events the first time it is asked for, so the
// server's worker and the routes share one.
func Dispatch(rt *env.Runtime) *Dispatcher {
	if d, ok := rt.Webhooks.(*Dispatcher); ok {
		return d
	}

	d := New(rt)
	rt.Webhooks = d

	return d
}

// Wake has the worker look now rather than at its next interval.
func (d *Dispatcher) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run posts due deliveries until ctx ends.
func (d *Dispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if _, err := d.Once(ctx); err != nil && ctx.Err() == nil {
			d.rt.Log.Warn("webhook round failed", "err", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-d.wake:
		}
	}
}

// Once claims the due deliveries and tries each, answering how many it tried.
func (d *Dispatcher) Once(ctx context.Context) (int, error) {
	claims, err := d.rt.Store.Webhook.Claim(ctx, time.Now().UTC(), lease(d.rt.Config.Webhooks.Timeout), batch)
	if err != nil {
		return 0, err
	}

	// A try that was made is recorded even when the server is stopping.
	record := context.WithoutCancel(ctx)

	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)
	for _, del := range claims {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()

			d.try(ctx, del)
			if err := d.rt.Store.Webhook.Finish(record, del); err != nil {
				d.rt.Log.Warn("webhook delivery not recorded", "delivery", del.ID, "err", err)
			}
		})
	}

	wg.Wait()

	return len(claims), nil
}

// lease is how long a batch is held: every round of parallel tries at the longest a try takes, and a margin.
func lease(timeout time.Duration) time.Duration {
	rounds := (batch + parallel - 1) / parallel

	return timeout*time.Duration(rounds) + 30*time.Second
}

// try posts one delivery and writes its outcome into it: delivered, pending with the next try, or failed. The claim
// has counted the try already, one claimed past the bound, whose outcome was never recorded, fails unposted.
func (d *Dispatcher) try(ctx context.Context, del *webhookmodel.Delivery) {
	now := time.Now().UTC()
	if del.Attempts > webhookmodel.MaxAttempts {
		del.State, del.FinishedAt = webhookmodel.Failed, &now
		del.LastError = cmp.Or(del.LastError, "no try was recorded")

		return
	}

	status, err := d.post(ctx, del)
	del.ResponseStatus, del.DurationMS = status, int(time.Since(now).Milliseconds())
	del.LastError = ""
	if err == nil {
		del.State, del.FinishedAt = webhookmodel.Delivered, &now

		return
	}

	del.LastError = errorText(err)
	if del.Attempts >= webhookmodel.MaxAttempts || errors.Is(err, errGone) {
		del.State, del.FinishedAt = webhookmodel.Failed, &now

		return
	}

	del.State, del.NextAttemptAt = webhookmodel.Pending, now.Add(retryAfter(del.Attempts))
}

// errGone is a delivery that cannot be made again: its webhook is off.
var errGone = errors.New("the webhook is turned off")

// post sends the delivery, answering the response status, an error for anything but a 2xx.
func (d *Dispatcher) post(ctx context.Context, del *webhookmodel.Delivery) (int, error) {
	w, sealed, err := d.rt.Store.Webhook.Get(ctx, del.WebhookID)
	if err != nil {
		return 0, err
	}

	if w == nil || !w.Active {
		return 0, errGone
	}

	secret, err := d.rt.Crypto.Decrypt(sealed)
	if err != nil {
		return 0, fmt.Errorf("the secret does not open: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(del.Payload))
	if err != nil {
		return 0, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "pkgyard-webhook")
	req.Header.Set(HeaderEvent, del.Event)
	req.Header.Set(HeaderDelivery, del.ID)
	req.Header.Set(HeaderSignature, Sign(secret, del.Payload))

	client, err := d.clients.Client(w.Proxy)
	if err != nil {
		return 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}

	defer func() { _ = resp.Body.Close() }()

	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	return resp.StatusCode, nil
}

// retryAfter is how long a failed try waits for the next: 30 seconds, doubled each time, an hour at most.
func retryAfter(attempts int) time.Duration {
	d := 30 * time.Second
	for range min(attempts-1, 7) {
		d *= 2
	}

	return min(d, time.Hour)
}

// enqueue queues an event for every webhook of its project that wants it. It runs in the publisher's goroutine, a
// request or the publisher, so it is quick and its failure is logged, never the caller's.
func (d *Dispatcher) enqueue(e eventbus.Event) {
	if e.ProjectID == "" || !isWebhookEvent(e.Type) {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	hooks, err := d.rt.Store.Webhook.List(ctx, e.ProjectID)
	if err != nil {
		d.rt.Log.Warn("webhooks of an event not read", "event", e.Type, "err", err)

		return
	}

	var wanted []*webhookmodel.Webhook
	for _, w := range hooks {
		if w.Wants(e.Type, e.RepoID) {
			wanted = append(wanted, w)
		}
	}

	if len(wanted) == 0 {
		return
	}

	if err := d.Queue(ctx, e, wanted...); err != nil {
		d.rt.Log.Warn("webhook deliveries not queued", "event", e.Type, "err", err)
	}
}

// Queue makes a delivery of an event for each webhook and wakes the worker.
func (d *Dispatcher) Queue(ctx context.Context, e eventbus.Event, hooks ...*webhookmodel.Webhook) error {
	p, err := d.rt.Store.Project.Get(ctx, e.ProjectID)
	if err != nil {
		return fmt.Errorf("the event's project: %w", err)
	}

	if p == nil {
		return fmt.Errorf("the event's project %s is gone", e.ProjectID)
	}

	payload := Payload{ID: ids.New(), Event: e.Type, At: e.At, Project: Ref{ID: p.ID, Name: p.Name}, Data: e.Payload}
	if payload.At.IsZero() {
		payload.At = time.Now().UTC()
	}

	if payload.Data == nil {
		payload.Data = map[string]any{}
	}

	if e.RepoID != "" {
		payload.Repo = &Ref{ID: e.RepoID, Name: e.Repo}
	}

	body, err := response.Marshal(payload)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	deliveries := make([]*webhookmodel.Delivery, 0, len(hooks))
	for _, w := range hooks {
		deliveries = append(deliveries, &webhookmodel.Delivery{ID: ids.New(), WebhookID: w.ID, EventID: payload.ID,
			Event: e.Type, Payload: body, State: webhookmodel.Pending, NextAttemptAt: now, CreatedAt: now})
	}

	if err := d.rt.Store.Webhook.Enqueue(ctx, deliveries); err != nil {
		return err
	}

	d.Wake()

	return nil
}

// Again queues a delivery once more with the payload it had, the event's id kept, and wakes the worker.
func (d *Dispatcher) Again(ctx context.Context, old *webhookmodel.Delivery) (*webhookmodel.Delivery, error) {
	now := time.Now().UTC()
	del := &webhookmodel.Delivery{ID: ids.New(), WebhookID: old.WebhookID, EventID: old.EventID, Event: old.Event,
		Payload: old.Payload, State: webhookmodel.Pending, NextAttemptAt: now, CreatedAt: now}
	if err := d.rt.Store.Webhook.Enqueue(ctx, []*webhookmodel.Delivery{del}); err != nil {
		return nil, err
	}

	d.Wake()

	return del, nil
}

func isWebhookEvent(t string) bool { return slices.Contains(webhookmodel.Events, t) }

// errorText is a failed try's error as stored: valid UTF-8 without NUL, which Postgres text refuses, and bounded.
func errorText(err error) string {
	s := strings.ReplaceAll(strings.ToValidUTF8(err.Error(), "\uFFFD"), "\x00", "")

	return text.Cut(s, 500)
}

// ErrPrivate is a connection refused because the address is not public and webhooks.allow_private is off.
var ErrPrivate = safehttp.ErrPrivate

// Client is the HTTP client a delivery without a proxy goes out with, see safehttp.Client.
func Client(cfg env.WebhooksConfig) *http.Client {
	return safehttp.Client(safehttp.Options{Timeout: cfg.Timeout, AllowPrivate: cfg.AllowPrivate})
}
