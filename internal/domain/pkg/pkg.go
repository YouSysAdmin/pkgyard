// Package pkg serves the packages of a repository: upload, list, read, download and delete.
package pkg

import (
	"github.com/yousysadmin/pkgyard/internal/core/env"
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
