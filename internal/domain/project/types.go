package project

import (
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

// Requests.

type projectInput struct {
	Name        string `json:"name"        validate:"required,min=2,max=40,hostname_rfc1123"`
	Description string `json:"description" validate:"max=500"`
}

type projectUpdate struct {
	Name        *string `json:"name"        validate:"omitempty,min=2,max=40,hostname_rfc1123"`
	Description *string `json:"description" validate:"omitempty,max=500"`
}

type roleInput struct {
	Name        string   `json:"name"        validate:"required,min=1,max=60"`
	Description string   `json:"description" validate:"max=500"`
	Permissions []string `json:"permissions" validate:"max=100"`
}

type roleUpdate struct {
	Name        *string   `json:"name"        validate:"omitempty,min=1,max=60"`
	Description *string   `json:"description" validate:"omitempty,max=500"`
	Permissions *[]string `json:"permissions" validate:"omitempty,max=100"`
}

type memberInput struct {
	// Role is a role of the project, by id or name.
	Role  string `json:"role"  validate:"max=60"`
	Owner bool   `json:"owner"`
}

// Responses.

// CatalogueResponse is every permission a role can hold.
type CatalogueResponse struct {
	Resources []permission.Definition `json:"resources"`
}

// ListResponse is the projects the caller sees.
type ListResponse struct {
	Projects []*projectmodel.Project `json:"projects"`
}

// GetResponse is one project.
type GetResponse struct {
	Project *projectmodel.Project `json:"project"`
}

// RolesResponse is a project's roles.
type RolesResponse struct {
	Roles []*projectmodel.Role `json:"roles"`
}

// RoleResponse is one role.
type RoleResponse struct {
	Role *projectmodel.Role `json:"role"`
}

// MembersResponse is a project's members.
type MembersResponse struct {
	Members []*projectmodel.Member `json:"members"`
}

// MemberResponse is one membership.
type MemberResponse struct {
	Member *projectmodel.Member `json:"member"`
}
