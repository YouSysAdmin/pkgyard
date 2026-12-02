package server

import (
	"context"
	"encoding/base64"
	"path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/authenticator"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// requireSession resolves the caller from the session cookie or a bearer header and refuses the request without one.
// The token names a sessions row, which is asked whether it is still live, so a revoked session
// stops working before its token expires. With services a service account token is taken too, which only the
// product API does: the console's own routes are for people.
func requireSession(rt *env.Runtime, services bool) fiber.Handler {
	secret := auth.SessionSecret(rt.Config)

	return func(c fiber.Ctx) error {
		rc, refusal, err := resolveSession(rt, secret, c, services)
		if err != nil {
			return response.Internal(c, err)
		}

		if refusal != "" {
			return response.Unauthorized(c, refusal)
		}

		// An account the installation holds to enrolling a second factor reaches
		// its own account routes and nothing else.
		if auth.OwesSecondFactor(rt.Config.Auth.RequireSecondFactor, rc.User) && !enrolPath(c.Path()) {
			return response.Forbidden(c, "this installation requires a second factor, add one on your account page first")
		}

		// A cookie is sent by the browser on any request it is told to make, so a write that arrives by cookie must
		// come from our own origin. A bearer header is set by code that already has the token and needs no such check.
		if rc.ViaCookie && c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead && !sameOrigin(c) {
			return response.Forbidden(c, "cross-site request refused")
		}

		domain.SetRequestContext(c, rc)

		return c.Next()
	}
}

// resolveSession reads the caller's credential and checks its sessions row and account, or with services the
// service account token it may be. A refusal is the reason the caller is not signed in, err a failure to find out.
func resolveSession(rt *env.Runtime, secret string, c fiber.Ctx, services bool) (*domain.RequestContext, string, error) {
	raw, viaCookie, ok := credential(rt.Config, c)
	if !ok {
		return nil, "session cookie sent more than once", nil
	}

	return resolveToken(rt, secret, c, raw, viaCookie, services)
}

// resolveToken checks a credential however it came, the cookie, a bearer header or the password of a Basic one.
func resolveToken(rt *env.Runtime, secret string, c fiber.Ctx, raw string, viaCookie, services bool) (*domain.RequestContext, string, error) {
	if raw == "" {
		return nil, domain.NoCredential, nil
	}

	if samodel.IsToken(raw) {
		if !services || viaCookie {
			return nil, "a service account token is for /api/v1 only", nil
		}

		return resolveService(rt, c, raw)
	}

	if tokenmodel.IsToken(raw) {
		if !services || viaCookie {
			return nil, "an access token is for /api/v1 and the repositories only", nil
		}

		return resolveAccess(rt, c, raw)
	}

	claims, err := authenticator.ParseToken(secret, raw)
	if err != nil {
		return nil, "session is not valid", nil
	}

	// A CLI token in the cookie would pass for a console session, and the console may mint CLI tokens.
	if claims.CLI && viaCookie {
		return nil, "a CLI token is sent as a bearer header", nil
	}

	now := time.Now().UTC()
	live, err := rt.Store.Session.Live(c.Context(), claims.SessionID, claims.UserID, now)
	if err != nil {
		return nil, "", err
	}

	if !live {
		return nil, "session has ended", nil
	}

	u, err := rt.Store.User.GetByID(c.Context(), claims.UserID)
	if err != nil {
		return nil, "", err
	}

	if u == nil || u.Disabled {
		return nil, "account is not available", nil
	}

	ua := c.Get(fiber.HeaderUserAgent)
	ua = text.Cut(ua, auth.MaxUserAgent)

	if err := rt.Store.Session.Touch(c.Context(), claims.SessionID, now, ua, c.IP()); err != nil {
		rt.Log.Warn("session touch failed", "session", claims.SessionID, "err", err)
	}

	return &domain.RequestContext{User: u, SessionID: claims.SessionID, ViaCookie: viaCookie}, "", nil
}

// resolveService checks a service account token: unexpired, not revoked, its account still there. The account is
// the request's user, named by its label, and its project is the request's whatever the request names.
func resolveService(rt *env.Runtime, c fiber.Ctx, raw string) (*domain.RequestContext, string, error) {
	now := time.Now().UTC()
	cred, err := rt.Store.ServiceAccount.Authenticate(c.Context(), crypto.HashToken(raw), now)
	if err != nil {
		return nil, "", err
	}

	if cred == nil {
		return nil, "the token is not valid, expired or revoked", nil
	}

	u, err := rt.Store.User.GetByID(c.Context(), cred.AccountID)
	if err != nil {
		return nil, "", err
	}

	if u == nil || u.Disabled || !u.IsService() {
		return nil, "account is not available", nil
	}

	if cred.LastUsedAt == nil || now.Sub(*cred.LastUsedAt) >= time.Minute {
		if err := rt.Store.ServiceAccount.TouchToken(c.Context(), cred.TokenID, now); err != nil {
			rt.Log.Warn("service account token touch failed", "token", cred.TokenID, "err", err)
		}
	}

	u.Email = samodel.Label(cred.ProjectName, cred.AccountName)

	return &domain.RequestContext{User: u, Service: cred}, "", nil
}

// resolveAccess checks an access token: unexpired and not revoked. A user with no id stands for it under the
// token's label, its project and permissions are set by requireProject.
func resolveAccess(rt *env.Runtime, c fiber.Ctx, raw string) (*domain.RequestContext, string, error) {
	now := time.Now().UTC()
	cred, err := rt.Store.AccessToken.Authenticate(c.Context(), crypto.HashToken(raw), now)
	if err != nil {
		return nil, "", err
	}

	if cred == nil {
		return nil, "the token is not valid, expired or revoked", nil
	}

	held, err := makerHolds(c.Context(), rt, cred)
	if err != nil {
		return nil, "", err
	}

	if !held {
		return nil, "the token is wider than what its maker holds now", nil
	}

	if cred.LastUsedAt == nil || now.Sub(*cred.LastUsedAt) >= time.Minute {
		if err := rt.Store.AccessToken.Touch(c.Context(), cred.TokenID, now); err != nil {
			rt.Log.Warn("access token touch failed", "token", cred.TokenID, "err", err)
		}
	}

	u := &usermodel.User{Email: tokenmodel.Label(cred.ProjectName, cred.Name), Role: usermodel.RoleMember,
		AccountType: usermodel.AccountToken}

	return &domain.RequestContext{User: u, Token: cred}, "", nil
}

// makerHolds reports whether the account that made a token still holds, in the token's project, all the token does:
// a member removed, narrowed or disabled takes the tokens they made with them, as does an account deleted.
func makerHolds(ctx context.Context, rt *env.Runtime, cred *tokenmodel.Credential) (bool, error) {
	if cred.CreatedBy == "" {
		return false, nil
	}

	u, err := rt.Store.User.GetByID(ctx, cred.CreatedBy)
	if err != nil || u == nil || u.Disabled {
		return false, err
	}

	maker := &domain.RequestContext{User: u}
	ok, err := project.ContextFor(ctx, rt.Store, maker, cred.ProjectID)
	if err != nil || !ok || maker.Project == nil {
		return false, err
	}

	return maker.Permissions.Covers(accesstoken.Permissions(cred.Permission).List()), nil
}

// requirePerson refuses a service account and an access token: managing members, roles and service accounts is a
// person's, whatever the account's role holds.
func requirePerson(h fiber.Handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		if !domain.GetRequestContext(c).IsPerson() {
			return response.Forbidden(c, "only a person may do this, not a service account or a token")
		}

		return h(c)
	}
}

// notToken refuses an access token, for what a token must not do even were its permissions to allow it.
func notToken(h fiber.Handler) fiber.Handler {
	return func(c fiber.Ctx) error {
		if domain.GetRequestContext(c).IsToken() {
			return response.Forbidden(c, "an access token may not do this")
		}

		return h(c)
	}
}

// authorization splits the Authorization header into its scheme and the value after it, both trimmed.
// A header of one word is a scheme with an empty value.
func authorization(c fiber.Ctx) (scheme, value string) {
	scheme, value, _ = strings.Cut(strings.TrimSpace(c.Get(fiber.HeaderAuthorization)), " ")

	return scheme, strings.TrimSpace(value)
}

// bearer is the token of an Authorization: Bearer header, the scheme in any case.
func bearer(c fiber.Ctx) (string, bool) {
	scheme, value := authorization(c)
	if !strings.EqualFold(scheme, "Bearer") || value == "" {
		return "", false
	}

	return value, true
}

// credential reads the bearer header first, then the session cookie of the console's scheme. ok is false when the
// cookie is sent more than once, since then the browser carries one set by another host.
func credential(cfg *env.Config, c fiber.Ctx) (raw string, viaCookie, ok bool) {
	if tok, ok := bearer(c); ok {
		return tok, false, true
	}

	v, ok := auth.ReadCookie(c, auth.SessionCookie(cfg))
	if !ok {
		return "", false, false
	}

	return v, v != "", true
}

// basicPassword is the password of a Basic authorization header, which is how apt, dnf, pacman and apk send a token.
// The user name is not looked at.
func basicPassword(c fiber.Ctx) (string, bool) {
	scheme, value := authorization(c)
	if !strings.EqualFold(scheme, "Basic") || value == "" {
		return "", false
	}

	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", false
	}

	_, password, ok := strings.Cut(string(decoded), ":")

	return password, ok
}

// repoCaller resolves who reads a private repository: a token as the password of a Basic header, as a bearer
// header, or the console's session cookie.
func repoCaller(rt *env.Runtime) func(c fiber.Ctx) (*domain.RequestContext, string, error) {
	secret := auth.SessionSecret(rt.Config)

	return func(c fiber.Ctx) (*domain.RequestContext, string, error) {
		rc, refusal, err := repoCredential(rt, secret, c)
		if err != nil || refusal != "" || rc == nil {
			return rc, refusal, err
		}

		// The console's rules for a session hold here too, whatever header carries it: an account that owes a
		// second factor reaches no repository.
		if auth.OwesSecondFactor(rt.Config.Auth.RequireSecondFactor, rc.User) {
			return nil, "this installation requires a second factor, add one on your account page first", nil
		}

		// A write must come from our own origin, not from another site's page. A browser may send a Basic
		// credential it cached after a prompt as readily as a cookie, so this holds for every credential.
		// Package tools send neither Origin nor Sec-Fetch-Site and pass.
		if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead && !sameOrigin(c) {
			return nil, "cross-site request refused", nil
		}

		return rc, "", nil
	}
}

// repoCredential resolves the credential a request to /r or /v2 carries: a Basic password, a bare Authorization
// value, a bearer header or the session cookie.
func repoCredential(rt *env.Runtime, secret string, c fiber.Ctx) (*domain.RequestContext, string, error) {
	if password, ok := basicPassword(c); ok {
		return resolveToken(rt, secret, c, password, false, true)
	}

	// gem push sends the API key as it is, with no scheme before it.
	if raw, value := authorization(c); raw != "" && value == "" {
		return resolveToken(rt, secret, c, raw, false, true)
	}

	return resolveSession(rt, secret, c, true)
}

// sameOrigin accepts a request the browser marks as same-origin, or one whose Origin matches the Host.
// Same-site is not enough: a sibling subdomain gets the Lax cookie too. A request carrying neither header,
// such as from a non-browser client with a cookie jar, is accepted too.
func sameOrigin(c fiber.Ctx) bool {
	switch c.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "cross-site", "same-site":
		return false
	}

	origin := c.Get(fiber.HeaderOrigin)
	if origin == "" {
		return true
	}

	origin = strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")

	return strings.EqualFold(origin, c.Host())
}

// requireSameOrigin refuses a sign-in step posted from another site, which would sign the browser
// in to an account of the sender's choosing.
func requireSameOrigin(c fiber.Ctx) error {
	if !sameOrigin(c) {
		return response.Forbidden(c, "cross-site request refused")
	}

	return c.Next()
}

// requireAdmin gates the routes that run the platform: accounts, projects and the audit trail.
func requireAdmin(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	if !rc.User.IsAdmin() {
		return response.Forbidden(c, "administrator access required")
	}

	return c.Next()
}

// enrolPath is what an account owing a second factor may still reach:
// its own account routes, but not a token for the CLI. The router matches without case and trailing slashes,
// so the path is compared the same way.
func enrolPath(p string) bool {
	p = strings.ToLower(path.Clean(p))

	return strings.HasPrefix(p, env.ConsolePath+"/api/auth/") && p != env.ConsolePath+"/api/auth/cli-token"
}
