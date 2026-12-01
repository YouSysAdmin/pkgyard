// Package accesstoken serves a project's access tokens: what a machine reads its repositories with and a CI job
// uploads with, scoped to the project or one repository, the secret shown once.
package accesstoken

import (
	"github.com/yousysadmin/pkgyard/internal/core/env"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
)

// secretBytes is the randomness of a token secret.
const secretBytes = 32

// Handler serves the token routes.
type Handler struct {
	Runtime *env.Runtime
}

// Permissions are what a token holds in its project: reading repositories and packages, with write uploading and
// with delete deleting too.
func Permissions(p tokenmodel.Permission) permission.Set {
	perms := []string{"repos:read", "packages:read"}
	switch p {
	case tokenmodel.Write:
		perms = append(perms, "packages:write")
	case tokenmodel.Delete:
		perms = append(perms, "packages:write", "packages:delete")
	}

	return permission.FromStrings(perms)
}
