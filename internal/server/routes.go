package server

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/window"
	"github.com/yousysadmin/pkgyard/internal/domain/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/domain/audit"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/domain/eventstream"
	"github.com/yousysadmin/pkgyard/internal/domain/gem"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
	"github.com/yousysadmin/pkgyard/internal/domain/npm"
	"github.com/yousysadmin/pkgyard/internal/domain/oci"
	pkgdomain "github.com/yousysadmin/pkgyard/internal/domain/pkg"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/domain/pypi"
	"github.com/yousysadmin/pkgyard/internal/domain/repo"
	"github.com/yousysadmin/pkgyard/internal/domain/serve"
	"github.com/yousysadmin/pkgyard/internal/domain/serviceaccount"
	"github.com/yousysadmin/pkgyard/internal/domain/signingkey"
	"github.com/yousysadmin/pkgyard/internal/domain/system"
	"github.com/yousysadmin/pkgyard/internal/domain/user"
	"github.com/yousysadmin/pkgyard/internal/domain/webhook"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	"github.com/yousysadmin/pkgyard/pkg"
)

// registerRoutes mounts everything. Two surfaces: /app/api is the console's own (sign-in, who am I),
// /api/v1 is the product API the console and the CLI both use. Access is decided by middleware
// at registration, never inside a handler.
func registerRoutes(app *fiber.App, rt *env.Runtime) {
	app.Get("/healthz", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "version": pkg.Version})
	})
	if token := rt.Config.Metrics.Token; token != "" {
		app.Get("/metrics", metricsHandler(rt, token))
	}

	app.Get("/readyz", func(c fiber.Ctx) error {
		if err := rt.DB.DB().PingContext(c.Context()); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "database unreachable"})
		}

		return c.JSON(fiber.Map{"status": "ok"})
	})

	app.Get("/", func(c fiber.Ctx) error {
		return c.Redirect().Status(fiber.StatusFound).To(env.ConsolePath + "/")
	})

	session := requireSession(rt, false)
	audited := auditLog(rt)

	ah := auth.NewHandler(rt)
	appAPI := app.Group(env.ConsolePath + "/api")

	// A budget per address and per step that takes a credential, so a sign-in of three steps
	// costs one of each and not three of one.
	signIn := func() fiber.Handler {
		return perMinute(max(rt.Config.RateLimit.LoginPerMinute, 1), "too many sign-in attempts, try again in a minute", nil)
	}
	appAPI.Get("/auth/options", ah.Options)
	appAPI.Post("/auth/login", requireSameOrigin, signIn(), audited, ah.Login)
	appAPI.Get("/auth/2fa", ah.Pending)
	appAPI.Post("/auth/2fa", requireSameOrigin, signIn(), audited, ah.SecondFactor)
	appAPI.Post("/auth/2fa/passkey/begin", requireSameOrigin, signIn(), ah.PasskeyLoginBegin)
	appAPI.Post("/auth/2fa/passkey/finish", requireSameOrigin, signIn(), audited, ah.PasskeyLoginFinish)
	appAPI.Get("/auth/oidc/start", signIn(), ah.OIDCStart)
	appAPI.Get("/auth/oidc/callback", signIn(), ah.OIDCCallback)
	appAPI.Post("/auth/logout", session, audited, ah.Logout)
	appAPI.Get("/auth/me", session, ah.Me)
	// An account tries its own password again with the sign-in budget, keyed by the account rather than the
	// address: a stolen session must not get unbounded guesses at the password that guards the factors.
	credential := perUser(rt.Config.RateLimit.LoginPerMinute, "too many attempts with the password, try again in a minute")
	appAPI.Post("/auth/password", session, credential, audited, ah.ChangePassword)
	appAPI.Get("/auth/sessions", session, ah.ListSessions)
	appAPI.Delete("/auth/sessions/:id", session, audited, ah.RevokeSession)
	appAPI.Post("/auth/cli-token", session, audited, ah.CLIToken)
	appAPI.Post("/auth/totp/setup", session, credential, audited, ah.TOTPSetup)
	appAPI.Post("/auth/totp/enable", session, audited, ah.TOTPEnable)
	appAPI.Post("/auth/totp/disable", session, audited, ah.TOTPDisable)
	appAPI.Post("/auth/recovery-codes", session, credential, audited, ah.RegenerateRecoveryCodes)
	appAPI.Get("/auth/passkeys", session, ah.PasskeyList)
	appAPI.Post("/auth/passkeys/begin", session, credential, audited, ah.PasskeyRegisterBegin)
	appAPI.Post("/auth/passkeys/finish", session, audited, ah.PasskeyRegisterFinish)
	appAPI.Patch("/auth/passkeys/:id", session, audited, ah.PasskeyRename)
	appAPI.Delete("/auth/passkeys/:id", session, credential, audited, ah.PasskeyDelete)
	// The stream cannot send headers, it names its project in ?project=.
	appAPI.Get("/events", session, requireProject(rt), (&eventstream.Handler{Runtime: rt}).Stream)

	// Every route declares what it requires, a permission in the request's project, the administrator,
	// or a session alone. TestEveryRouteDeclaresAccess refuses one that does not.
	// The product API alone takes a service account token as well.
	api := gated{r: app.Group("/api/v1", requireSession(rt, true), audited, requireProject(rt)), prefix: "/api/v1"}
	// What an account may start in a minute: a token made, a package uploaded.
	actions := perUser(rt.Config.RateLimit.ActionsPerMinute, "too many actions started, try again in a minute")
	const (
		get, post, patch, put, del = fiber.MethodGet, fiber.MethodPost, fiber.MethodPatch, fiber.MethodPut, fiber.MethodDelete
		read, write, remove        = permission.ActionRead, permission.ActionWrite, permission.ActionDelete
		members                    = permission.ResourceMembers
		repos, packages, keys      = permission.ResourceRepos, permission.ResourcePackages, permission.ResourceKeys
		tokens, webhooks           = permission.ResourceTokens, permission.ResourceWebhooks
	)

	prh := &project.Handler{Runtime: rt}
	api.open(get, "/permissions", prh.Catalogue)
	api.open(get, "/projects", prh.List)
	api.admin(post, "/projects", prh.Create)
	api.admin(patch, "/projects/:id", prh.Update)
	api.admin(del, "/projects/:id", prh.Delete)
	api.perm(get, "/project/roles", members, read, prh.Roles)
	api.perm(post, "/project/roles", members, write, requirePerson(prh.CreateRole))
	api.perm(patch, "/project/roles/:id", members, write, requirePerson(prh.UpdateRole))
	api.perm(del, "/project/roles/:id", members, remove, requirePerson(prh.DeleteRole))
	api.perm(get, "/project/members", members, read, prh.Members)
	api.perm(put, "/project/members/:user", members, write, requirePerson(prh.PutMember))
	api.perm(del, "/project/members/:user", members, remove, requirePerson(prh.DeleteMember))

	// A project's owners and the administrators manage its service accounts, see serviceaccount.Handler.managed.
	sah := &serviceaccount.Handler{Runtime: rt}
	api.open(get, "/projects/:id/service-accounts", requirePerson(sah.List))
	api.open(post, "/projects/:id/service-accounts", requirePerson(sah.Create))
	api.open(patch, "/projects/:id/service-accounts/:sa", requirePerson(sah.Update))
	api.open(del, "/projects/:id/service-accounts/:sa", requirePerson(sah.Delete))
	api.open(post, "/projects/:id/service-accounts/:sa/tokens", requirePerson(sah.CreateToken))
	api.open(del, "/projects/:id/service-accounts/:sa/tokens/:token", requirePerson(sah.RevokeToken))

	rh := &repo.Handler{Runtime: rt}
	api.perm(get, "/repos", repos, read, rh.List)
	api.perm(post, "/repos", repos, write, rh.Create)
	api.perm(get, "/repos/:repo", repos, read, rh.Get)
	api.perm(patch, "/repos/:repo", repos, write, rh.Update)
	api.perm(del, "/repos/:repo", repos, remove, rh.Delete)
	api.perm(get, "/repos/:repo/cache", repos, read, rh.Cache)
	api.perm(get, "/repos/:repo/upstream-packages", repos, read, rh.UpstreamPackages)
	api.perm(del, "/repos/:repo/cache", repos, write, rh.ClearCache)
	api.perm(del, "/repos/:repo/cache/file", repos, write, rh.DropCachedFile)
	api.perm(get, "/repos/:repo/refresh", repos, read, rh.GetRefresh)
	api.perm(put, "/repos/:repo/refresh", repos, write, rh.SetRefresh)
	api.perm(del, "/repos/:repo/refresh", repos, write, rh.DeleteRefresh)
	api.perm(post, "/repos/:repo/refresh/run", repos, write, rh.RunRefresh)
	api.perm(post, "/repos/:repo/publish", repos, write, rh.Publish)
	api.perm(get, "/repos/:repo/setup", repos, read, rh.Setup)

	ph := &pkgdomain.Handler{Runtime: rt}
	api.perm(get, "/repos/:repo/packages", packages, read, ph.List)
	api.perm(post, "/repos/:repo/packages", packages, write, ph.Upload)
	api.perm(get, "/repos/:repo/packages/:id", packages, read, ph.Get)
	api.perm(get, "/repos/:repo/packages/:id/file", packages, read, ph.File)
	api.perm(del, "/repos/:repo/packages/:id", packages, remove, ph.Delete)
	api.perm(post, "/repos/:repo/promote", packages, write, ph.Promote)
	api.perm(get, "/repos/:repo/snapshots", repos, read, ph.Snapshots)
	api.perm(post, "/repos/:repo/snapshots", packages, write, ph.CreateSnapshot)
	api.perm(del, "/repos/:repo/snapshots/:format/:dist", packages, remove, ph.DeleteSnapshot)

	mi := mirror.New(rt)
	rh.Mirror = mi
	oh := &oci.Handler{Runtime: rt, Mirror: mi}
	api.perm(get, "/repos/:repo/images", packages, read, oh.Images)
	api.perm(del, "/repos/:repo/images/tag", packages, remove, oh.DeleteTag)
	api.perm(del, "/repos/:repo/images/manifest", packages, remove, oh.DeleteManifest)
	api.perm(del, "/repos/:repo/images/image", packages, remove, oh.DeleteImage)
	api.perm(get, "/repos/:repo/sync", repos, read, oh.SyncRules)
	api.perm(post, "/repos/:repo/sync", repos, write, oh.CreateSync)
	api.perm(patch, "/repos/:repo/sync/:id", repos, write, oh.UpdateSync)
	api.perm(del, "/repos/:repo/sync/:id", repos, write, oh.DeleteSync)
	api.perm(post, "/repos/:repo/sync/:id/run", repos, write, oh.RunSync)

	kh := &signingkey.Handler{Runtime: rt}
	api.perm(get, "/keys", keys, read, kh.List)
	api.perm(post, "/keys", keys, write, kh.Create)
	api.perm(get, "/keys/:key", keys, read, kh.Get)
	api.perm(del, "/keys/:key", keys, remove, kh.Delete)

	// A token is made by a person or a service account, never by another token.
	th := &accesstoken.Handler{Runtime: rt}
	api.perm(get, "/tokens", tokens, read, th.List)
	api.perm(post, "/tokens", tokens, write, notToken(th.Create), actions)
	api.perm(del, "/tokens/:token", tokens, remove, th.Delete)

	wh := &webhook.Handler{Runtime: rt, Dispatcher: webhook.Dispatch(rt)}
	api.perm(get, "/webhooks", webhooks, read, wh.List)
	api.perm(post, "/webhooks", webhooks, write, wh.Create)
	api.perm(get, "/webhooks/:webhook", webhooks, read, wh.Get)
	api.perm(patch, "/webhooks/:webhook", webhooks, write, wh.Update)
	api.perm(del, "/webhooks/:webhook", webhooks, remove, wh.Delete)
	api.perm(post, "/webhooks/:webhook/ping", webhooks, write, wh.Ping, actions)
	api.perm(get, "/webhooks/:webhook/deliveries/:delivery", webhooks, read, wh.Delivery)
	api.perm(post, "/webhooks/:webhook/deliveries/:delivery/redeliver", webhooks, write, wh.Redeliver, actions)

	syh := &system.Handler{Runtime: rt}
	api.open(get, "/system", syh.Get)
	api.admin(get, "/system/config", syh.Config)
	api.admin(post, "/system/collect", syh.Collect)
	api.open(get, "/outbound/proxies", syh.Proxies)

	uh := &user.Handler{Runtime: rt}
	api.admin(get, "/users", uh.List)
	api.admin(post, "/users", uh.Create)
	api.admin(patch, "/users/:id", uh.Update)
	api.admin(del, "/users/:id", uh.Delete)

	auh := &audit.Handler{Runtime: rt}
	api.admin(get, "/audit", auh.List)

	// What package managers read, public or by token, beside the API.
	sv := &serve.Handler{Runtime: rt, Caller: repoCaller(rt), Failures: window.New(), Mirror: mi,
		NPM: &npm.Handler{Runtime: rt, Mirror: mi}, Gem: &gem.Handler{Runtime: rt},
		PyPI: &pypi.Handler{Runtime: rt, Mirror: mi}, OCI: oh}
	// What the repositories serve is data, files of anybody's making on the console's origin: nothing in it runs. The
	// browse listing sets a policy of its own.
	inert := func(c fiber.Ctx) error {
		c.Set("Content-Security-Policy", "default-src 'none'; sandbox")

		return c.Next()
	}
	app.Use(repo.ServePrefix, inert)
	app.Use("/v2", inert)

	app.Get(repo.ServePrefix+"/:project/:repo/*", sv.Serve)
	// npm publish and npm dist-tag write through the registry itself, gem push and gem yank through the source.
	app.Post(repo.ServePrefix+"/:project/:repo/*", audited, sv.Serve)
	app.Put(repo.ServePrefix+"/:project/:repo/*", audited, sv.Serve)
	app.Delete(repo.ServePrefix+"/:project/:repo/*", audited, sv.Serve)

	// The OCI registry, at the root clients take it at. A manifest pushed or removed is audited, a blob's chunks
	// would drown the trail.
	manifests := func(c fiber.Ctx) error {
		if strings.Contains(c.Path(), "/manifests/") {
			return audited(c)
		}

		return c.Next()
	}
	app.Get("/v2", sv.Registry)
	app.Get("/v2/*", sv.Registry)
	for _, method := range []string{fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete} {
		app.Add([]string{method}, "/v2/*", manifests, sv.Registry)
	}

	// The SPA last, so no api route is shadowed by its fallback.
	mountConsole(app, consoleFS())
}
