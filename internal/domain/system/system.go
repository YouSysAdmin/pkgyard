// Package system answers the System page: the build, the storage backend, the replicas and the settings.
package system

import (
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/publish"
	"github.com/yousysadmin/pkgyard/pkg"
)

// Handler serves the system routes.
type Handler struct {
	Runtime *env.Runtime
}

// Response describes the installation.
type Response struct {
	Version     string `json:"version"`
	ConsolePath string `json:"console_path"`
	PublicURL   string `json:"public_url"`

	// Storage is the blob backend, fs or s3.
	Storage string `json:"storage"`

	// Replicas are the read replicas and their state, empty with none and for anyone but an administrator.
	Replicas []database.ReplicaStatus `json:"replicas"`
}

// ProxiesResponse are the names of outbound.proxies, what a repository or a webhook may pick, direct besides.
type ProxiesResponse struct {
	Proxies []string `json:"proxies"`
}

// ConfigResponse is every setting, the secrets left out.
type ConfigResponse struct {
	Settings []env.Setting `json:"settings"`
}

// Get answers the System page. Replica names and errors describe the database, an administrator's to see.
func (h *Handler) Get(c fiber.Ctx) error {
	cfg := h.Runtime.Config
	out := Response{
		Version:     pkg.Version,
		ConsolePath: env.ConsolePath,
		PublicURL:   cfg.Server.PublicURL,
		Storage:     cfg.Storage.Backend,
		Replicas:    []database.ReplicaStatus{},
	}

	if domain.GetRequestContext(c).SharedWriter() && h.Runtime.DB != nil {
		out.Replicas = h.Runtime.DB.ReplicaStatus()
	}

	return response.Success(c, out)
}

// Config answers the settings, an administrator's: secrets are never in it, but paths, hosts and switches say a lot
// about the installation.
func (h *Handler) Config(c fiber.Ctx) error {
	return response.Success(c, ConfigResponse{Settings: env.Settings(h.Runtime.Config)})
}

// Proxies answers the names of outbound.proxies for the choice a repository or a webhook makes, never their
// addresses: those are the operator's.
func (h *Handler) Proxies(c fiber.Ctx) error {
	return response.Success(c, ProxiesResponse{Proxies: h.Runtime.Config.Outbound.ProxyNames()})
}

// CollectResponse is what a collection deleted: the stored files nothing named any more, and their bytes.
type CollectResponse struct {
	Deleted int   `json:"deleted"`
	Freed   int64 `json:"freed"`
	// GraceSeconds is how old a file had to be to go, younger ones wait for a later collection.
	GraceSeconds int `json:"grace_seconds"`
}

// Collect deletes the stored files nothing names any more, now rather than at the next collection, those stored
// within retention.blob_grace kept: an upload in flight stores its file before its row.
func (h *Handler) Collect(c fiber.Ctx) error {
	grace := h.Runtime.Config.Retention.BlobGrace
	deleted, freed, err := publish.CollectGarbage(c.Context(), h.Runtime, time.Now().UTC().Add(-grace))
	if err != nil {
		return response.Internal(c, err)
	}

	h.Runtime.Log.Info("collected blobs", "deleted", deleted, "bytes", freed)

	return response.Success(c, CollectResponse{Deleted: deleted, Freed: freed, GraceSeconds: int(grace.Seconds())})
}
