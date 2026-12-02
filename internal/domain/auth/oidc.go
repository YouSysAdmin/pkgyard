package auth

import (
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	coreoidc "github.com/yousysadmin/pkgyard/internal/core/oidc"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/audit"
	auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// Options serves GET /auth/options: what the sign-in page offers.
func (h *Handler) Options(c fiber.Ctx) error {
	out := OptionsResponse{}
	if h.OIDC != nil {
		out.OIDC = &OIDCOption{Name: h.Runtime.Config.Auth.OIDC.Name, StartURL: coreoidc.StartPath}
	}

	return response.Success(c, out)
}

func (h *Handler) stateSecret() []byte {
	return []byte(crypto.DeriveKey(h.Runtime.Config.Auth.JWTSecret, crypto.KeyOIDCState))
}

func (h *Handler) stateCookie(value string, ttl time.Duration) *fiber.Cookie {
	// Lax, the provider's redirect back is a top level navigation from another site and must carry it.
	path := cookiePath(h.Runtime.Config, env.ConsolePath+"/api/auth/oidc")

	return h.cookie(cookieName(h.Runtime.Config, coreoidc.StateCookie), value, path, fiber.CookieSameSiteLaxMode,
		time.Now().Add(ttl))
}

// toLogin sends the browser back to the sign-in page with a message.
// The reason in the trail and the log is never in the URL.
func toLogin(c fiber.Ctx, msg string) error {
	return c.Redirect().Status(fiber.StatusFound).To(env.ConsolePath + "/login?error=" + url.QueryEscape(msg))
}

// OIDCStart serves GET /auth/oidc/start: off to the provider.
func (h *Handler) OIDCStart(c fiber.Ctx) error {
	if h.OIDC == nil {
		return toLogin(c, "Single sign-on is not configured")
	}

	redirect, cookie, err := h.OIDC.Authorize(c.Context(), h.stateSecret())
	if err != nil {
		h.Runtime.Log.Error("single sign-on start failed", "err", err)

		return toLogin(c, "The identity provider cannot be reached")
	}

	c.Cookie(h.stateCookie(cookie, coreoidc.StateTTL))

	return c.Redirect().Status(fiber.StatusFound).To(redirect)
}

// OIDCCallback serves GET /auth/oidc/callback: the provider's answer checked, the account found or made,
// and the session opened, or the second step asked for when the account holds a second factor here.
func (h *Handler) OIDCCallback(c fiber.Ctx) error {
	if h.OIDC == nil {
		return toLogin(c, "Single sign-on is not configured")
	}

	cookie, single := ReadCookie(c, cookieName(h.Runtime.Config, coreoidc.StateCookie))
	c.Cookie(h.stateCookie("", -time.Hour))

	if !single {
		h.Runtime.Log.Warn("single sign-on state cookie sent more than once", "addr", c.IP())

		return toLogin(c, "Single sign-on failed, try again")
	}

	if e := c.Query("error"); e != "" {
		h.Runtime.Log.Warn("identity provider refused", "error", e, "description", c.Query("error_description"))

		return toLogin(c, "The identity provider refused the sign-in")
	}

	claims, err := h.OIDC.Exchange(c.Context(), h.stateSecret(), c.Query("state"), c.Query("code"), cookie)
	if err != nil {
		h.Runtime.Log.Warn("single sign-on failed", "err", err, "addr", c.IP())

		return toLogin(c, "Single sign-on failed, try again")
	}

	if err := h.OIDC.Admit(claims); err != nil {
		h.Runtime.Log.Warn("single sign-on denied", "email", claims.Email, "reason", err)
		h.auditOIDC(c, nil, claims.Email, "tried to sign in with single sign-on", err.Error())

		return toLogin(c, "Access denied")
	}

	u, created, err := h.oidcAccount(c, claims)
	if err != nil {
		h.Runtime.Log.Warn("single sign-on has no account", "email", claims.Email, "reason", err)
		h.auditOIDC(c, nil, claims.Email, "tried to sign in with single sign-on", err.Error())

		return toLogin(c, "No account for "+claims.Email+", ask an administrator")
	}

	if created {
		h.auditOIDC(c, u, u.Email, "registered with single sign-on as "+u.Role, "")
	}

	if u.Disabled {
		h.auditOIDC(c, u, u.Email, "tried to sign in with single sign-on", "the account is disabled")

		return toLogin(c, "This account is disabled")
	}

	domain.SetRequestContext(c, &domain.RequestContext{User: u})

	// A local account linked by email keeps its own second factor, the provider's word
	// stands for the password, not for both.
	if u.ManagesOwnCredentials() && u.HasSecondFactor() {
		if _, err := h.challenge(c, u, "oidc"); err != nil {
			return response.Internal(c, err)
		}

		h.auditOIDC(c, u, u.Email, "signed in with single sign-on, a second factor was asked", "")

		return c.Redirect().Status(fiber.StatusFound).To(env.ConsolePath + "/login?second_factor=1")
	}

	if _, err := h.signedIn(c, u, "oidc"); err != nil {
		return response.Internal(c, err)
	}

	h.auditOIDC(c, u, u.Email, "signed in with single sign-on", "")

	return c.Redirect().Status(fiber.StatusFound).To(env.ConsolePath + "/")
}

// oidcAccount finds the account for the claims: by the linked subject, then by email, then a new one when auto_register
// allows, created says it was made now. A provider account's role follows its groups when group rules are set.
func (h *Handler) oidcAccount(c fiber.Ctx, claims *coreoidc.Claims) (*usermodel.User, bool, error) {
	ctx := c.Context()
	cfg := h.Runtime.Config.Auth.OIDC
	issuer := h.OIDC.Issuer()

	u, err := h.Runtime.Store.User.GetByIdentity(ctx, issuer, claims.Subject)
	if err != nil {
		return nil, false, err
	}

	// An email finds an account no subject of this issuer holds yet. One linked to another subject is someone
	// else's, the address handed on at the provider.
	if u == nil {
		if u, err = h.Runtime.Store.User.Get(ctx, claims.Email); err != nil {
			return nil, false, err
		}

		if u != nil {
			linked, err := h.Runtime.Store.User.HasIdentity(ctx, issuer, u.ID)
			if err != nil {
				return nil, false, err
			}

			if linked {
				return nil, false, errors.New("the email belongs to an account linked to another subject of the provider")
			}
		}
	}

	groupRoles := len(cfg.AdminGroups) > 0
	created := false
	switch {
	case u == nil:
		if !cfg.AutoRegister {
			return nil, false, errors.New("auto_register is off")
		}

		u = &usermodel.User{
			ID:          ids.New(),
			Email:       claims.Email,
			Role:        cfg.DefaultRole,
			AccountType: usermodel.AccountOIDC,
		}
		if groupRoles {
			u.Role = h.roleFromGroups(claims)
		}

		if err := h.Runtime.Store.User.Put(ctx, u); err != nil {
			return nil, false, fmt.Errorf("saving the account: %w", err)
		}

		created = true
	case u.Disabled:
		return u, false, nil
	case u.AccountType == usermodel.AccountOIDC && groupRoles:
		// The role alone, a whole row written back could undo what an administrator changed meanwhile.
		if role := h.roleFromGroups(claims); role != u.Role {
			if err := h.Runtime.Store.User.SetRole(ctx, u.ID, role); err != nil {
				return nil, false, fmt.Errorf("saving the role: %w", err)
			}
		}
	}

	// A local account that holds a second factor is not linked on the provider's word alone, its second factor is
	// still to be passed. It is found by its email instead.
	if !u.ManagesOwnCredentials() || !u.HasSecondFactor() {
		if err := h.Runtime.Store.User.LinkIdentity(ctx, issuer, claims.Subject, u.ID, claims.Email); err != nil {
			h.Runtime.Log.Warn("identity not linked", "user", u.ID, "err", err)
		}
	}

	u, err = h.Runtime.Store.User.GetByID(ctx, u.ID)
	if err == nil && u == nil {
		err = errors.New("the account is gone")
	}

	return u, created, err
}

func (h *Handler) roleFromGroups(claims *coreoidc.Claims) string {
	cfg := h.Runtime.Config.Auth.OIDC
	switch {
	case len(cfg.AdminGroups) > 0 && h.OIDC.InGroups(claims, cfg.AdminGroups):
		return usermodel.RoleAdmin
	default:
		return cfg.DefaultRole
	}
}

// CLIToken serves POST /auth/cli-token: a new session for the CLI, made from a console that is already signed in.
// It is how an account whose sign-in needs a browser, a passkey or the identity provider, reaches the CLI.
func (h *Handler) CLIToken(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	// Only the console mints one: a CLI token that could mint its successors would never expire.
	if !rc.ViaCookie {
		return response.Forbidden(c, "a CLI token is made from the console")
	}

	// Named for its machine on first use, see SessionStore.Touch.
	tok, sess, err := h.newSession(c, rc.User, sessmodel.UnusedAgent, h.Runtime.Config.Auth.CLISessionTTL, true)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, CLITokenResponse{Token: tok, ExpiresAt: sess.ExpiresAt})
}

// auditOIDC records a single sign-on step, which arrives as a GET the audit middleware leaves out.
func (h *Handler) auditOIDC(c fiber.Ctx, u *usermodel.User, email, summary, reason string) {
	e := &auditmodel.Entry{
		ID: ids.New(), UserEmail: email, Summary: summary, Outcome: "ok",
		Action: "GET " + env.ConsolePath + "/api/auth/oidc/callback",
		Method: c.Method(), Path: c.Path(), Status: fiber.StatusFound, RemoteAddr: c.IP(),
	}
	if u != nil {
		e.UserID = u.ID
	}

	if reason != "" {
		e.Outcome, e.Error = "refused", reason
	}

	audit.Record(c, h.Runtime, e)
}
