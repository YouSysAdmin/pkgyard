// Package store declares the per-domain store interfaces and the Store that collects them.
// It depends on models only, so core/env can hold a Store without importing any domain package.
package store

import (
	"context"
	"time"

	auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"
)

// Store is every domain store, handed to handlers through the Runtime.
type Store struct {
	User    UserStore
	Session SessionStore
	Passkey PasskeyStore
	Project ProjectStore
	Audit   AuditStore

	// ServiceAccount holds the projects' accounts for automation and their tokens.
	ServiceAccount ServiceAccountStore

	Repo       RepoStore
	Package    PackageStore
	SigningKey SigningKeyStore
	Publish    PublishStore

	// AccessToken holds the tokens that read and upload to repositories.
	AccessToken AccessTokenStore

	// Webhook holds the endpoints a project's events go to and their deliveries.
	Webhook WebhookStore

	// Mirror holds the repositories' upstreams and their caches.
	Mirror MirrorStore

	// NPM holds the dist-tags of npm packages.
	NPM NPMStore

	// OCI holds the manifests, tags and blobs of OCI repositories.
	OCI OCIStore
}

// AuditFilter narrows the trail.
type AuditFilter struct {
	UserID string

	// Action is a word of the summary or of the route.
	Action  string
	Target  string
	Outcome string

	// ProjectID keeps the entries made in that project.
	ProjectID string
}

// AuditStore appends and pages the write trail.
type AuditStore interface {
	Put(ctx context.Context, e *auditmodel.Entry) error
	List(ctx context.Context, f AuditFilter, limit, offset int) ([]*auditmodel.Entry, int, error)
	DeleteOlder(ctx context.Context, before time.Time) (int, error)
}
