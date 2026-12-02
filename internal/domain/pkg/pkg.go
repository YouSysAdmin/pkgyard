// Package pkg serves the packages of a repository: upload, list, read, download and delete.
package pkg

import (
	"maps"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// The events a package's changes publish.
const (
	EventUploaded = "package.uploaded"
	EventDeleted  = "package.deleted"
)

// The codes of an upload's conflict: the package is already in its place, which a pipeline run again may skip, or
// another file holds its path, which it must not.
const (
	ConflictExists    = "exists"
	ConflictPathTaken = "path_taken"
)

// Handler serves the package routes.
type Handler struct {
	Runtime *env.Runtime
}

// Publish tells of a package uploaded or deleted, one payload for every format, extra added to it.
func Publish(rt *env.Runtime, kind string, r *repomodel.Repo, p *repomodel.Package, extra map[string]any) {
	payload := map[string]any{"id": p.ID, "name": p.Name, "version": p.Version, "arch": p.Arch, "format": p.Format,
		"dist": p.Dist, "component": p.Component, "path": p.Path, "sha256": p.BlobHash, "size": p.Size}
	maps.Copy(payload, extra)
	rt.Events.Publish(eventbus.Event{Type: kind, RepoID: r.ID, Repo: r.Name, ProjectID: r.ProjectID, Payload: payload})
}
