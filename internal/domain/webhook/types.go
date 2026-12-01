package webhook

import (
	"encoding/json/jsontext"

	webhookmodel "github.com/yousysadmin/pkgyard/internal/models/webhook"
)

// Requests.

// createInput makes a webhook. Repo narrows it to one repository's events, Events to those named, both empty for
// every one. Active nil is on.
type createInput struct {
	Name   string   `json:"name"   validate:"required,slug"`
	URL    string   `json:"url"    validate:"required,max=2048"`
	Events []string `json:"events" validate:"max=32"`
	Repo   string   `json:"repo"   validate:"max=64"`
	Active *bool    `json:"active"`
	Proxy  string   `json:"proxy"  validate:"max=32"`
}

// updateInput changes a webhook, what is left out stays. Repo "" takes every repository again. RotateSecret makes a
// new secret, answered this once.
type updateInput struct {
	Name         *string   `json:"name"          validate:"omitempty,slug"`
	URL          *string   `json:"url"           validate:"omitempty,max=2048"`
	Events       *[]string `json:"events"        validate:"omitempty,max=32"`
	Repo         *string   `json:"repo"          validate:"omitempty,max=64"`
	Active       *bool     `json:"active"`
	Proxy        *string   `json:"proxy"         validate:"omitempty,max=32"`
	RotateSecret bool      `json:"rotate_secret"`
}

// Responses.

// ListResponse is the project's webhooks and the events one may name.
type ListResponse struct {
	Webhooks []*webhookmodel.Webhook `json:"webhooks"`
	Events   []string                `json:"events"`
}

// GetResponse is a webhook with its newest deliveries. Secret is set when it was just made, the one time it is
// shown.
type GetResponse struct {
	Webhook    *webhookmodel.Webhook    `json:"webhook"`
	Deliveries []*webhookmodel.Delivery `json:"deliveries"`
	Secret     string                   `json:"secret,omitempty"`
}

// DeliveryResponse is one delivery with the body it posts.
type DeliveryResponse struct {
	Delivery *webhookmodel.Delivery `json:"delivery"`
	Payload  jsontext.Value         `json:"payload,omitempty"`
}
