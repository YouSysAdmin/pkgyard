package webhook

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// secretBytes is the randomness of a webhook secret.
const secretBytes = 32

// shownDeliveries is how many deliveries a webhook's page lists.
const shownDeliveries = 50

// List answers the project's webhooks, every project's to one looking at them all.
func (h *Handler) List(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	list, err := h.Runtime.Store.Webhook.List(c.Context(), rc.ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Webhooks: list, Events: webhookmodel.Events})
}

// Create makes a webhook in the request's project, answering its secret this once.
func (h *Handler) Create(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	if rc.ProjectID() == "" {
		return response.BadRequest(c, "a webhook is made in a project, choose one first")
	}

	in, ok, resp := validation.Bind[createInput](c)
	if !ok {
		return resp
	}

	w := &webhookmodel.Webhook{ID: ids.New(), ProjectID: rc.ProjectID(), Name: in.Name, Active: true}
	if in.Active != nil {
		w.Active = *in.Active
	}

	var err error
	if w.URL, err = checkURL(in.URL); err != nil {
		return response.BadRequest(c, err.Error())
	}

	if w.Events, err = checkEvents(in.Events); err != nil {
		return response.BadRequest(c, err.Error())
	}

	if err := h.setRepo(c, w, in.Repo); err != nil {
		return err
	}

	if w.Proxy, err = h.Runtime.Config.Outbound.PickProxy(in.Proxy); err != nil {
		return response.BadRequest(c, err.Error())
	}

	secret, sealed, err := h.newSecret()
	if err != nil {
		return response.Internal(c, err)
	}

	if err := h.Runtime.Store.Webhook.Create(c.Context(), w, sealed, rc.User.ID); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a webhook named "+in.Name)
		}

		return response.Internal(c, err)
	}

	w.CreatedBy = rc.User.Email

	return response.Created(c, GetResponse{Webhook: w, Deliveries: []*webhookmodel.Delivery{}, Secret: secret})
}

// Get answers a webhook, by id or name, with its newest deliveries.
func (h *Handler) Get(c fiber.Ctx) error {
	w, err := h.load(c)
	if err != nil {
		return err
	}

	return h.answer(c, w, "")
}

func (h *Handler) answer(c fiber.Ctx, w *webhookmodel.Webhook, secret string) error {
	deliveries, err := h.Runtime.Store.Webhook.Deliveries(c.Context(), w.ID, shownDeliveries)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, GetResponse{Webhook: w, Deliveries: deliveries, Secret: secret})
}

// Update changes a webhook: its name, address, events, repository, whether it is on, and with rotate_secret its
// secret, answered this once.
func (h *Handler) Update(c fiber.Ctx) error {
	w, err := h.load(c)
	if err != nil {
		return err
	}

	in, ok, resp := validation.Bind[updateInput](c)
	if !ok {
		return resp
	}

	if in.Name != nil {
		w.Name = *in.Name
	}

	if in.URL != nil {
		if w.URL, err = checkURL(*in.URL); err != nil {
			return response.BadRequest(c, err.Error())
		}
	}

	if in.Events != nil {
		if w.Events, err = checkEvents(*in.Events); err != nil {
			return response.BadRequest(c, err.Error())
		}
	}

	if in.Repo != nil {
		if err := h.setRepo(c, w, *in.Repo); err != nil {
			return err
		}
	}

	if in.Active != nil {
		w.Active = *in.Active
	}

	if in.Proxy != nil {
		if w.Proxy, err = h.Runtime.Config.Outbound.PickProxy(*in.Proxy); err != nil {
			return response.BadRequest(c, err.Error())
		}
	}

	secret, sealed := "", ""
	if in.RotateSecret {
		if secret, sealed, err = h.newSecret(); err != nil {
			return response.Internal(c, err)
		}
	}

	if err := h.Runtime.Store.Webhook.Update(c.Context(), w, sealed); err != nil {
		if database.UniqueViolation(err, "") {
			return response.Conflict(c, "the project already has a webhook named "+w.Name)
		}

		return response.Internal(c, err)
	}

	return h.answer(c, w, secret)
}

// Delete removes a webhook with its deliveries.
func (h *Handler) Delete(c fiber.Ctx) error {
	w, err := h.load(c)
	if err != nil {
		return err
	}

	if err := h.Runtime.Store.Webhook.Delete(c.Context(), w.ID); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// Ping queues a ping to the webhook, whatever events it takes, to try its address and secret.
func (h *Handler) Ping(c fiber.Ctx) error {
	w, err := h.load(c)
	if err != nil {
		return err
	}

	if !w.Active {
		return response.Conflict(c, "the webhook is turned off, turn it on to send it anything")
	}

	e := eventbus.Event{Type: webhookmodel.Ping, ProjectID: w.ProjectID,
		Payload: map[string]any{"webhook": w.Name, "message": "a test delivery from pkgyard"}}
	if err := h.Dispatcher.Queue(c.Context(), e, w); err != nil {
		return response.Internal(c, err)
	}

	return h.answer(c, w, "")
}

// Delivery answers one delivery of the webhook with the body it posts.
func (h *Handler) Delivery(c fiber.Ctx) error {
	_, del, err := h.loadDelivery(c)
	if err != nil {
		return err
	}

	return response.Success(c, DeliveryResponse{Delivery: del, Payload: del.Payload})
}

// Redeliver queues a delivery again, the same body, the event's id kept so the receiver tells a repeat.
func (h *Handler) Redeliver(c fiber.Ctx) error {
	w, old, err := h.loadDelivery(c)
	if err != nil {
		return err
	}

	if !w.Active {
		return response.Conflict(c, "the webhook is turned off, turn it on to send it anything")
	}

	del, err := h.Dispatcher.Again(c.Context(), old)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Created(c, DeliveryResponse{Delivery: del})
}

// load resolves :webhook, by id or name in the request's project, by id alone to one looking at every project.
func (h *Handler) load(c fiber.Ctx) (*webhookmodel.Webhook, error) {
	rc := domain.GetRequestContext(c)
	ref := c.Params("webhook")

	return domain.LoadWhere(c, "webhook not found", func(ctx context.Context) (*webhookmodel.Webhook, error) {
		if rc.ProjectID() != "" {
			return h.Runtime.Store.Webhook.Find(ctx, rc.ProjectID(), ref)
		}

		if !ids.Valid(ref) {
			return nil, nil
		}

		w, _, err := h.Runtime.Store.Webhook.Get(ctx, ref)

		return w, err
	}, func(*webhookmodel.Webhook) bool { return true })
}

func (h *Handler) loadDelivery(c fiber.Ctx) (*webhookmodel.Webhook, *webhookmodel.Delivery, error) {
	w, err := h.load(c)
	if err != nil {
		return nil, nil, err
	}

	del, err := domain.LoadWhere(c, "delivery not found", func(ctx context.Context) (*webhookmodel.Delivery, error) {
		if !ids.Valid(c.Params("delivery")) {
			return nil, nil
		}

		return h.Runtime.Store.Webhook.Delivery(ctx, w.ID, c.Params("delivery"))
	}, func(*webhookmodel.Delivery) bool { return true })
	if err != nil {
		return nil, nil, err
	}

	return w, del, nil
}

// setRepo narrows the webhook to the repository ref names in its project, "" to every repository.
func (h *Handler) setRepo(c fiber.Ctx, w *webhookmodel.Webhook, ref string) error {
	if ref == "" {
		w.RepoID, w.Repo = "", ""

		return nil
	}

	r, err := h.Runtime.Store.Repo.Find(c.Context(), w.ProjectID, ref)
	if err != nil {
		return response.Internal(c, err)
	}

	if r == nil {
		return response.BadRequest(c, "repo names no repository of the project")
	}

	w.RepoID, w.Repo = r.ID, r.Name

	return nil
}

// newSecret makes a webhook secret and seals it for the database.
func (h *Handler) newSecret() (secret, sealed string, err error) {
	secret = webhookmodel.SecretPrefix + crypto.RandomToken(secretBytes)
	sealed, err = h.Runtime.Crypto.Encrypt(secret)

	return secret, sealed, err
}

// checkURL takes an http or https address with a host. Whether the host may be reached is decided when a delivery
// connects, by the address it resolves to.
func checkURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("url must be an http or https address")
	}

	// Every reader of the webhook sees its URL, the receiver checks the signature instead.
	if u.User != nil {
		return "", errors.New("url must not carry credentials, the receiver checks " + HeaderSignature + " instead")
	}

	return u.String(), nil
}

// checkEvents takes the events a webhook may name, once each, in the catalogue's order.
func checkEvents(in []string) ([]string, error) {
	out := []string{}
	for _, e := range webhookmodel.Events {
		if slices.Contains(in, e) {
			out = append(out, e)
		}
	}

	for _, e := range in {
		if !slices.Contains(webhookmodel.Events, e) {
			return nil, fmt.Errorf("%q is not an event, name one of %s", e, strings.Join(webhookmodel.Events, ", "))
		}
	}

	return out, nil
}
