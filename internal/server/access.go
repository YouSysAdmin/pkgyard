package server

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

// ProjectHeader names the project a request is about, by id or name. An event stream,
// which cannot send headers, passes ?project= instead.
const ProjectHeader = "X-Pkgyard-Project"

// requireProject resolves the request's project and what the caller holds in it, see project.ContextFor.
// A project the caller does not belong to answers as one that does not exist, except to a service account,
// which is refused any project but its own.
func requireProject(rt *env.Runtime) fiber.Handler {
	return func(c fiber.Ctx) error {
		rc, err := domain.Caller(c)
		if err != nil {
			return err
		}

		ref := cmp.Or(c.Get(ProjectHeader), c.Query("project"))
		// An access token holds what it was made with, in its project, whatever the request names.
		if rc.IsToken() {
			if ref != "" && ref != rc.Token.ProjectID && ref != rc.Token.ProjectName {
				return response.Forbidden(c, "an access token works in its own project only")
			}

			rc.Project = &projectmodel.Project{ID: rc.Token.ProjectID, Name: rc.Token.ProjectName}
			rc.Permissions = accesstoken.Permissions(rc.Token.Permission)

			return c.Next()
		}

		// A service account works in its own project alone, which a request need not name.
		if rc.IsService() {
			if ref != "" && ref != rc.Service.ProjectID && ref != rc.Service.ProjectName {
				return response.Forbidden(c, "a service account works in its own project only")
			}

			ref = rc.Service.ProjectID
		}

		ok, err := project.ContextFor(c.Context(), rt.Store, rc, ref)
		if err != nil {
			return response.Internal(c, err)
		}

		if !ok {
			return response.BadRequest(c, "no such project")
		}

		return c.Next()
	}
}

// can gates a route on one permission in the request's project.
func can(r permission.Resource, a permission.Action) fiber.Handler {
	return func(c fiber.Ctx) error {
		rc, err := domain.Caller(c)
		if err != nil {
			return err
		}

		if rc.Project == nil && !rc.User.IsAdmin() {
			return response.BadRequest(c, "choose a project: the console's switcher, pkgyard project use, or the "+ProjectHeader+" header")
		}

		if !rc.Permissions.Has(r, a) {
			return response.Forbidden(c, fmt.Sprintf("your role in %s does not allow %s:%s", rc.Project.Name, r, a))
		}

		return c.Next()
	}
}

// declared is what every /api/v1 route requires, filled as the routes are registered, for the test that
// refuses a route that declares nothing.
var declared = map[string]string{}

// gated registers routes with what each requires: a permission, the administrator, or only a session.
type gated struct {
	r      fiber.Router
	prefix string
}

// add registers a route whose handlers run in order, and records what it requires.
func (g gated) add(method, path, requires string, handlers ...fiber.Handler) {
	declared[method+" "+g.prefix+path] = requires
	rest := make([]any, 0, len(handlers)-1)
	for _, h := range handlers[1:] {
		rest = append(rest, h)
	}

	g.r.Add([]string{method}, path, handlers[0], rest...)
}

// perm registers h behind a permission, with before running between the check and the handler.
func (g gated) perm(method, path string, r permission.Resource, a permission.Action, h fiber.Handler, before ...fiber.Handler) {
	g.add(method, path, string(permission.Of(r, a)), append(append([]fiber.Handler{can(r, a)}, before...), h)...)
}

func (g gated) admin(method, path string, h fiber.Handler) {
	g.add(method, path, "admin", requireAdmin, h)
}

// open registers h behind a session alone, with before running ahead of it.
func (g gated) open(method, path string, h fiber.Handler, before ...fiber.Handler) {
	g.add(method, path, "session", append(slices.Clone(before), h)...)
}

// perUser limits a route per signed-in account, max calls a minute, answering 429 past it. It sits after
// requireSession, which put the account in the request.
func perUser(max int, msg string) fiber.Handler {
	return perMinute(max, msg, func(c fiber.Ctx) string {
		rc := domain.GetRequestContext(c)
		if rc.IsToken() {
			return "token:" + rc.Token.TokenID
		}

		if rc != nil && rc.User != nil {
			return rc.User.ID
		}

		return c.IP()
	})
}

// perMinute limits a route to max calls a minute for each key, the client address when key is nil, answering 429
// with msg past it. A max of 0 (a Config built in code, Validate refuses it in a loaded one) sets no limit, as the
// agent listener's limiter does.
func perMinute(max int, msg string, key func(fiber.Ctx) string) fiber.Handler {
	if max <= 0 {
		return func(c fiber.Ctx) error { return c.Next() }
	}

	return limiter.New(limiter.Config{
		Max:          max,
		Expiration:   time.Minute,
		KeyGenerator: key,
		LimitReached: func(c fiber.Ctx) error {
			return response.Coded(c, fiber.StatusTooManyRequests, msg)
		},
	})
}
