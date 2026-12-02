package project

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Find resolves a project named by id or name, (nil, nil) for none.
func Find(ctx context.Context, st *store.Store, ref string) (*projectmodel.Project, error) {
	if ids.Valid(ref) {
		return st.Project.Get(ctx, ref)
	}

	return st.Project.GetByName(ctx, ref)
}

// FindRole is the project's role named by id or name, nil for none.
func FindRole(ctx context.Context, st *store.Store, projectID, ref string) (*projectmodel.Role, error) {
	roles, err := st.Project.Roles(ctx, projectID)
	if err != nil {
		return nil, err
	}

	for _, r := range roles {
		if r.ID == ref || strings.EqualFold(r.Name, ref) {
			return r, nil
		}
	}

	return nil, nil
}

// LoadRole is the project's role ref names for a request that assigns it, a 400 on the role field for none.
func LoadRole(c fiber.Ctx, st *store.Store, projectID, ref string) (*projectmodel.Role, error) {
	r, err := FindRole(c.Context(), st, projectID, ref)
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if r == nil {
		return nil, response.BadRequestFields(c, "the project has no role "+ref,
			[]validation.FieldError{{Field: "role", Rule: "role", Message: "not a role of the project"}})
	}

	return r, nil
}

// FindAccount is the person's account named by id or email, nil for none. A service account is never one.
func FindAccount(ctx context.Context, st *store.Store, ref string) (*usermodel.User, error) {
	ref = strings.TrimSpace(ref)
	if !ids.Valid(ref) {
		return st.User.Get(ctx, strings.ToLower(ref))
	}

	u, err := st.User.GetByID(ctx, ref)
	if err != nil || u == nil || u.IsService() {
		return nil, err
	}

	return u, nil
}

// ContextFor fills rc with the project ref names, by id or name, and what the caller holds in it. An administrator
// holds everything everywhere, and with no project named keeps looking at every project. A member names one of
// its projects, or with exactly one is in it without naming it. False when ref names a project the caller does
// not reach, which answers as one that does not exist.
func ContextFor(ctx context.Context, st *store.Store, rc *domain.RequestContext, ref string) (bool, error) {
	if rc.User.IsAdmin() {
		rc.Owner, rc.Permissions = true, permission.NewSet(permission.All)
		if ref == "" {
			return true, nil
		}

		p, err := Find(ctx, st, ref)
		if err != nil || p == nil {
			return false, err
		}

		rc.Project = p

		return true, nil
	}

	access, err := st.Project.Access(ctx, rc.User.ID)
	if err != nil {
		return false, err
	}

	if ref == "" && len(access) == 1 {
		ref = access[0].ProjectID
	}

	found := false
	rc.Permissions = permission.Set{}
	for _, a := range access {
		if ref != a.ProjectID && ref != a.Name {
			continue
		}

		found = true
		rc.Project = &projectmodel.Project{ID: a.ProjectID, Name: a.Name}
		rc.Owner, rc.Permissions = a.Owner, permission.FromStrings(a.Permissions)
		if a.Owner {
			rc.Permissions = permission.NewSet(permission.All)
		}
	}

	return ref == "" || found, nil
}
