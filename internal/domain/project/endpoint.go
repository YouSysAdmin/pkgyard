package project

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Handler serves projects, their roles and members.
type Handler struct {
	Runtime *env.Runtime
}

// Catalogue lists every permission, for the role editor.
func (h *Handler) Catalogue(c fiber.Ctx) error {
	return response.Success(c, CatalogueResponse{Resources: permission.Registry})
}

// List is every project for an administrator, a member's own ones otherwise, a token's own one.
func (h *Handler) List(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)

	// An access token is of one project and no account, it sees that project alone.
	if rc.IsToken() {
		p, err := h.Runtime.Store.Project.Get(c.Context(), rc.Token.ProjectID)
		if err != nil || p == nil {
			return response.Internal(c, err)
		}

		return response.Success(c, ListResponse{Projects: []*projectmodel.Project{p}})
	}

	userID := rc.User.ID
	if rc.User.IsAdmin() {
		userID = ""
	}

	projects, err := h.Runtime.Store.Project.List(c.Context(), userID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, ListResponse{Projects: projects})
}

// Create adds a project with one role, Operators, holding everything, so the first members have something to be given.
func (h *Handler) Create(c fiber.Ctx) error {
	in, ok, resp := validation.Bind[projectInput](c)
	if !ok {
		return resp
	}

	p := &projectmodel.Project{ID: ids.New(), Name: strings.ToLower(in.Name), Description: in.Description}
	role := &projectmodel.Role{
		ID: ids.New(), ProjectID: p.ID, Name: "Operators", Description: "Everything in the project.",
		Permissions: []string{permission.All},
	}
	if err := h.Runtime.Store.Project.Create(c.Context(), p, role); err != nil {
		return response.Internal(c, err)
	}

	return response.Created(c, GetResponse{Project: p})
}

func (h *Handler) loadProject(c fiber.Ctx) (*projectmodel.Project, error) {
	return domain.Load(c, "project", func(ctx context.Context) (*projectmodel.Project, error) {
		return h.Runtime.Store.Project.Get(ctx, c.Params("id"))
	})
}

// Update renames a project or changes its description.
func (h *Handler) Update(c fiber.Ctx) error {
	p, resp := h.loadProject(c)
	if resp != nil {
		return resp
	}

	in, ok, resp := validation.Bind[projectUpdate](c)
	if !ok {
		return resp
	}

	if in.Name != nil {
		*in.Name = strings.ToLower(*in.Name)
	}

	if err := h.Runtime.Store.Project.Update(c.Context(), p.ID, in.Name, in.Description); err != nil {
		return response.Internal(c, err)
	}

	// Read again: it may be gone meanwhile, or changed by another request too.
	if p, resp = h.loadProject(c); resp != nil {
		return resp
	}

	return response.Success(c, GetResponse{Project: p})
}

// Delete removes a project that owns nothing any more. One with repositories or anything else
// is refused until they are moved or gone.
func (h *Handler) Delete(c fiber.Ctx) error {
	p, resp := h.loadProject(c)
	if resp != nil {
		return resp
	}

	if err := h.Runtime.Store.Project.Delete(c.Context(), p.ID); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// current is the request's project, which the role and member routes need:
// an administrator looking at every project has to pick one.
func current(c fiber.Ctx) (*domain.RequestContext, error) {
	return domain.InProject(c, "roles and members are a project's")
}

// Roles lists the project's roles.
func (h *Handler) Roles(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	roles, err := h.Runtime.Store.Project.Roles(c.Context(), rc.ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, RolesResponse{Roles: roles})
}

// checkPermissions refuses an unknown permission, and one the caller does not hold:
// a role can be no wider than whoever writes it.
func checkPermissions(c fiber.Ctx, rc *domain.RequestContext, perms []string) error {
	for _, p := range perms {
		if !permission.Valid(p) {
			return response.BadRequest(c, fmt.Sprintf("%s is not a permission, see GET /api/v1/permissions", p))
		}
	}

	if !rc.Permissions.Covers(perms) {
		return response.Forbidden(c, "a role cannot grant what you do not hold yourself")
	}

	return nil
}

// CreateRole adds a role to the project.
func (h *Handler) CreateRole(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	in, ok, resp := validation.Bind[roleInput](c)
	if !ok {
		return resp
	}

	if resp := checkPermissions(c, rc, in.Permissions); resp != nil {
		return resp
	}

	r := &projectmodel.Role{
		ID: ids.New(), ProjectID: rc.ProjectID(), Name: in.Name, Description: in.Description,
		Permissions: in.Permissions,
	}
	if r.Permissions == nil {
		r.Permissions = []string{}
	}

	if err := h.uniqueRoleName(c, r); err != nil {
		return err
	}

	if err := h.Runtime.Store.Project.PutRole(c.Context(), r); err != nil {
		return response.Internal(c, err)
	}

	return response.Created(c, RoleResponse{Role: r})
}

// uniqueRoleName refuses a name another role of the project has in any case: Operators and operators side by side
// would be two roles a person cannot tell apart in a member's role select.
func (h *Handler) uniqueRoleName(c fiber.Ctx, r *projectmodel.Role) error {
	roles, err := h.Runtime.Store.Project.Roles(c.Context(), r.ProjectID)
	if err != nil {
		return response.Internal(c, err)
	}

	for _, other := range roles {
		if other.ID != r.ID && strings.EqualFold(other.Name, r.Name) {
			return response.Conflict(c, fmt.Sprintf("the project has a role named %s already", other.Name))
		}
	}

	return nil
}

func (h *Handler) loadRole(c fiber.Ctx, rc *domain.RequestContext) (*projectmodel.Role, error) {
	return domain.Load(c, "role", func(ctx context.Context) (*projectmodel.Role, error) {
		return h.Runtime.Store.Project.Role(ctx, rc.ProjectID(), c.Params("id"))
	})
}

// UpdateRole changes a role. It is held to the same bound as writing one: the caller covers the new permissions and
// those the role has, or a narrower member could strip a wider role. Its name counts too, members are given roles by
// it: a wide role renamed to what a narrow one was called would be handed out in its place.
func (h *Handler) UpdateRole(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	r, resp := h.loadRole(c, rc)
	if resp != nil {
		return resp
	}

	if !rc.Permissions.Covers(r.Permissions) {
		return response.Forbidden(c, "the role grants what you do not hold yourself")
	}

	in, ok, resp := validation.Bind[roleUpdate](c)
	if !ok {
		return resp
	}

	if in.Permissions != nil {
		if resp := checkPermissions(c, rc, *in.Permissions); resp != nil {
			return resp
		}
	}

	if in.Name != nil {
		r.Name = *in.Name
		if err := h.uniqueRoleName(c, r); err != nil {
			return err
		}
	}

	updated, err := h.Runtime.Store.Project.UpdateRole(c.Context(), r,
		store.RoleChange{Name: in.Name, Description: in.Description, Permissions: in.Permissions})
	if err != nil {
		return response.Internal(c, err)
	}

	if !updated {
		return response.Conflict(c, "the role was changed meanwhile, look at it again")
	}

	if r, resp = h.loadRole(c, rc); resp != nil {
		return resp
	}

	return response.Success(c, RoleResponse{Role: r})
}

// DeleteRole removes a role nobody holds.
func (h *Handler) DeleteRole(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	r, resp := h.loadRole(c, rc)
	if resp != nil {
		return resp
	}

	if resp := checkPermissions(c, rc, r.Permissions); resp != nil {
		return resp
	}

	if _, err := h.Runtime.Store.Project.DeleteRole(c.Context(), rc.ProjectID(), r.ID); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// Members lists the project's members.
func (h *Handler) Members(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	members, err := h.Runtime.Store.Project.Members(c.Context(), rc.ProjectID())
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, MembersResponse{Members: members})
}

// PutMember adds a user to the project or changes its role. Only an owner adds one or makes and unmakes owners,
// and a role is handed out only by one who holds all it grants.
func (h *Handler) PutMember(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	// One who cannot add a member is not told which accounts exist either.
	const ownersAdd = "only an owner adds a member, members:write changes the role of one"
	u, err := FindAccount(c.Context(), h.Runtime.Store, c.Params("user"))
	if err != nil {
		return response.Internal(c, err)
	}

	if u == nil && rc.Owner {
		return response.NotFound(c, "no such account")
	}

	var existing *projectmodel.Member
	if u != nil {
		if existing, err = h.Runtime.Store.Project.Member(c.Context(), rc.ProjectID(), u.ID); err != nil {
			return response.Internal(c, err)
		}
	}

	// Who is in the project is its owners' word: a second project changes how the account's own requests are read,
	// it is no longer in its one project without naming it. The same answer for an account that is not there and
	// one that is no member, before the body is read, so neither is told apart.
	if existing == nil && !rc.Owner {
		return response.Forbidden(c, ownersAdd)
	}

	in, ok, resp := validation.Bind[memberInput](c)
	if !ok {
		return resp
	}

	if (in.Owner || (existing != nil && existing.Owner)) && !rc.Owner {
		return response.Forbidden(c, "only an owner makes or unmakes owners")
	}

	if existing != nil {
		if resp := h.coversRole(c, rc, existing.RoleID); resp != nil {
			return resp
		}
	}

	m := &projectmodel.Member{ProjectID: rc.ProjectID(), UserID: u.ID, Owner: in.Owner}
	if in.Role != "" {
		role, resp := LoadRole(c, h.Runtime.Store, rc.ProjectID(), in.Role)
		if resp != nil {
			return resp
		}

		if resp := checkPermissions(c, rc, role.Permissions); resp != nil {
			return resp
		}

		m.RoleID = role.ID
	}

	if !m.Owner && m.RoleID == "" {
		return response.BadRequest(c, "give a role, or make the member an owner")
	}

	if err := h.Runtime.Store.Project.PutMember(c.Context(), m); err != nil {
		if errors.Is(err, ErrLastOwner) {
			return response.Conflict(c, err.Error())
		}

		return response.Internal(c, err)
	}

	out, err := h.Runtime.Store.Project.Member(c.Context(), rc.ProjectID(), u.ID)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, MemberResponse{Member: out})
}

// coversRole refuses a caller narrower than the role a member holds now, who could otherwise strip a wider
// member by reassigning or removing it.
func (h *Handler) coversRole(c fiber.Ctx, rc *domain.RequestContext, roleID string) error {
	if roleID == "" {
		return nil
	}

	role, err := h.Runtime.Store.Project.Role(c.Context(), rc.ProjectID(), roleID)
	if err != nil {
		return response.Internal(c, err)
	}

	if role != nil && !rc.Permissions.Covers(role.Permissions) {
		return response.Forbidden(c, "the member holds a role wider than yours")
	}

	return nil
}

// DeleteMember takes a user out of the project, an owner only by an owner, never the last one.
func (h *Handler) DeleteMember(c fiber.Ctx) error {
	rc, resp := current(c)
	if resp != nil {
		return resp
	}

	// An account that is not there and one that is no member answer alike, a member is not told which exist.
	var u *usermodel.User
	m, err := domain.LoadWhere(c, "not a member", func(ctx context.Context) (*projectmodel.Member, error) {
		var err error
		if u, err = FindAccount(ctx, h.Runtime.Store, c.Params("user")); err != nil || u == nil {
			return nil, err
		}

		return h.Runtime.Store.Project.Member(ctx, rc.ProjectID(), u.ID)
	}, nil)
	if err != nil {
		return err
	}

	if m.Owner && !rc.Owner {
		return response.Forbidden(c, "only an owner removes an owner")
	}

	if resp := h.coversRole(c, rc, m.RoleID); resp != nil {
		return resp
	}

	if _, err := h.Runtime.Store.Project.DeleteMember(c.Context(), rc.ProjectID(), u.ID); err != nil {
		if errors.Is(err, ErrLastOwner) {
			return response.Conflict(c, err.Error())
		}

		return response.Internal(c, err)
	}

	return response.NoContent(c)
}
