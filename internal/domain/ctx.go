package domain

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// NoCredential is the refusal of a request that sent no credential at all, as against one that sent a wrong one.
const NoCredential = "authentication required"

// RequestContext is who is calling, and in which project.
type RequestContext struct {
	User      *usermodel.User
	SessionID string

	// ViaCookie says the credential was the session cookie rather than a bearer header,
	// which is what the cross-site check cares about.
	ViaCookie bool

	// Service is the token a service account called with, nil for a person. User is then the account's users row,
	// its Email the account's label, and the project is fixed to the account's own.
	Service *samodel.Credential

	// Token is the access token the request came with, nil for anything else. User then stands for it, with no id
	// and the token's label, the project and the permissions are the token's.
	Token *tokenmodel.Credential

	// Project is the project the request is about, nil for an administrator looking at every project.
	// Permissions are what the caller holds in it, Owner says the caller owns it.
	Project     *projectmodel.Project
	Owner       bool
	Permissions permission.Set
}

// ProjectID is the project every query of the request is limited to, empty only
// for an administrator looking at everything.
func (rc *RequestContext) ProjectID() string {
	if rc == nil || rc.Project == nil {
		return ""
	}

	return rc.Project.ID
}

// Can reports one permission in the request's project.
func (rc *RequestContext) Can(r permission.Resource, a permission.Action) bool {
	return rc != nil && rc.Permissions.Has(r, a)
}

// IsService reports a call made with a service account token.
func (rc *RequestContext) IsService() bool { return rc != nil && rc.Service != nil }

// IsToken reports a call made with an access token.
func (rc *RequestContext) IsToken() bool { return rc != nil && rc.Token != nil }

// IsPerson reports a call made by a person, neither a service account nor an access token.
func (rc *RequestContext) IsPerson() bool {
	return rc != nil && rc.User != nil && !rc.IsService() && !rc.IsToken()
}

// Repo is the one repository the request may reach, empty for any of its project: an access token's limit.
func (rc *RequestContext) Repo() string {
	if rc.IsToken() {
		return rc.Token.RepoID
	}

	return ""
}

// SharedWriter reports whether the caller may change shared objects, those of no project: administrators only.
func (rc *RequestContext) SharedWriter() bool {
	return rc != nil && rc.User != nil && rc.User.IsAdmin()
}

// Reaches reports whether an object of projectID is the caller's to see: its own project's, or shared,
// or anything for an administrator looking at every project.
func (rc *RequestContext) Reaches(projectID string) bool {
	if rc == nil {
		return false
	}

	if rc.Project == nil {
		return rc.SharedWriter()
	}

	return projectID == "" || projectID == rc.Project.ID
}

// Writes reports whether an object of projectID may be changed by the caller: an administrator anything,
// a member its own project's, never a shared one.
func (rc *RequestContext) Writes(projectID string) bool {
	if rc.SharedWriter() {
		return true
	}

	return projectID != "" && rc.Project != nil && projectID == rc.Project.ID
}

const localsKey = "pkgyard.request"

// SetRequestContext stores the context on the request.
func SetRequestContext(c fiber.Ctx, rc *RequestContext) {
	c.Locals(localsKey, rc)
}

// GetRequestContext reads it back, nil on an unauthenticated route.
func GetRequestContext(c fiber.Ctx) *RequestContext {
	rc, _ := c.Locals(localsKey).(*RequestContext)

	return rc
}

// Caller is the request's context with its user, a 401 for a route reached without a session.
func Caller(c fiber.Ctx) (*RequestContext, error) {
	rc := GetRequestContext(c)
	if rc == nil || rc.User == nil {
		return nil, response.Unauthorized(c, NoCredential)
	}

	return rc, nil
}

// Actor is the id and email of the user making the request, empty for none: what a stored change records as
// made by whom.
func Actor(c fiber.Ctx) (id, email string) {
	if rc := GetRequestContext(c); rc != nil && rc.User != nil {
		return rc.User.ID, rc.User.Email
	}

	return "", ""
}

// Owned checks an object of projectID the request is about to read, or with write to change. Another project's object
// answers as missing, a shared one is read by everyone and changed by administrators only. Nil means go on.
func Owned(c fiber.Ctx, projectID string, write bool, what string) error {
	rc := GetRequestContext(c)
	if !rc.Reaches(projectID) {
		return response.NotFound(c, what+" not found")
	}

	if write && !rc.Writes(projectID) {
		return response.Forbidden(c, "a shared "+what+" is changed by administrators only")
	}

	return nil
}

// Load fetches the object a request names and answers a missing one as 404 "<kind> not found". The error returned
// is always the written response, so a caller passes it up as is.
func Load[T any](c fiber.Ctx, kind string, get func(ctx context.Context) (*T, error)) (*T, error) {
	return LoadWhere(c, kind+" not found", get, nil)
}

// LoadWhere is Load with the caller's own condition and 404 message: an object that is missing, or that ok refuses,
// is answered as missing, so what the condition hides reads like what does not exist. ok nil takes any object.
func LoadWhere[T any](c fiber.Ctx, missing string, get func(ctx context.Context) (*T, error), ok func(*T) bool) (*T, error) {
	v, err := get(c.Context())
	if err != nil {
		return nil, response.Internal(c, err)
	}

	if v == nil || (ok != nil && !ok(v)) {
		return nil, response.NotFound(c, missing)
	}

	return v, nil
}

// LoadOwned is Load followed by Owned: the object must be the caller's to see, and to change when write is set.
// project reads the owning project off the object.
func LoadOwned[T any](
	c fiber.Ctx, kind string, write bool, get func(ctx context.Context) (*T, error), project func(*T) string,
) (*T, error) {
	v, err := Load(c, kind, get)
	if err != nil {
		return nil, err
	}

	if err := Owned(c, project(v), write, kind); err != nil {
		return nil, err
	}

	return v, nil
}

// LoadIn is Load for what belongs to one project and is never shared, a node or its history: another project's, and
// one of no project, answer as missing to a caller in a project. project reads it off the object.
func LoadIn[T any](c fiber.Ctx, kind string, get func(ctx context.Context) (*T, error), project func(*T) string) (*T, error) {
	v, err := Load(c, kind, get)
	if err != nil {
		return nil, err
	}

	if p := GetRequestContext(c).ProjectID(); p != "" && project(v) != p {
		return nil, response.NotFound(c, kind+" not found")
	}

	return v, nil
}

// UsableIn reports whether an object of objProject, a group or an environment, may be used by something of project:
// it is that project's or shared.
func UsableIn(objProject, project string) bool { return objProject == "" || objProject == project }
