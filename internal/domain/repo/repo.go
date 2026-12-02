// Package repo serves the repositories of a project: create, change and delete them, and the places they hold
// packages in.
package repo

import (
	"cmp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// The events a repository's changes publish.
const (
	EventCreated = "repo.created"
	EventChanged = "repo.changed"
	EventDeleted = "repo.deleted"
)

// ServePrefix is where repositories are served: /r/<project>/<repo>/...
const ServePrefix = "/r"

// Handler serves the repository routes.
type Handler struct {
	Runtime *env.Runtime

	// Mirror fetches the keys an OS mirror's upstream signs with, from where it publishes them.
	Mirror *mirror.Mirror
}

// PublicBase is the server's address as clients reach it: server.public_url when it is set, otherwise the address
// the request came to.
func PublicBase(c fiber.Ctx, cfg *env.Config) string {
	return cmp.Or(strings.TrimSuffix(cfg.Server.PublicURL, "/"), c.BaseURL())
}

// URL is the address a client is pointed at for a repository: server.public_url when it is set, otherwise the
// address the request came to.
func URL(c fiber.Ctx, cfg *env.Config, r *repomodel.Repo) string {
	return PublicBase(c, cfg) + ServePrefix + "/" + r.Project + "/" + r.Name + "/"
}

// ImageBase is where an OCI repository's images are named from, host/project/repository, as docker takes it: the
// public URL's host, or the request's.
func ImageBase(c fiber.Ctx, cfg *env.Config, r *repomodel.Repo) string {
	_, host, _ := strings.Cut(PublicBase(c, cfg), "://")

	return host + "/" + r.Project + "/" + r.Name
}

// Address is a repository's address as its clients take it: an OCI repository's image base, a URL otherwise.
func Address(c fiber.Ctx, cfg *env.Config, r *repomodel.Repo) string {
	if r.Type == repomodel.OCI {
		return ImageBase(c, cfg, r)
	}

	return URL(c, cfg, r)
}

func (h *Handler) publish(kind string, r *repomodel.Repo) {
	h.Runtime.Events.Publish(eventbus.Event{Type: kind, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID})
}
