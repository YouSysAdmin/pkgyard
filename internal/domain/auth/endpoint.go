package auth

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/yousysadmin/pkgyard/internal/core/authenticator"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	coreoidc "github.com/yousysadmin/pkgyard/internal/core/oidc"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// CookieName carries the session JWT in a browser, under its __Host- name on an https console (SessionCookie). The CLI
// sends the same token as a bearer header instead.
const CookieName = "pkgyard_session"

// BcryptCost is the work factor for stored passwords.
const BcryptCost = 12

// Handler serves the auth routes.
type Handler struct {
	Runtime *env.Runtime

	// OIDC is the identity provider, nil when none is configured.
	OIDC *coreoidc.Provider
}

// NewHandler builds the handler and, when one is configured, the identity provider.
// The provider is discovered on its first use.
func NewHandler(rt *env.Runtime) *Handler {
	h := &Handler{Runtime: rt}
	if o := rt.Config.Auth.OIDC; o.Enabled() {
		h.OIDC = coreoidc.New(coreoidc.Config{
			Issuer:               o.Issuer,
			ClientID:             o.ClientID,
			ClientSecret:         o.ClientSecret,
			RedirectURL:          strings.TrimRight(rt.Config.Server.PublicURL, "/") + coreoidc.CallbackPath,
			Scopes:               o.Scopes,
			RequireEmailVerified: o.RequireEmailVerified,
			AllowedDomains:       o.AllowedDomains,
			AllowedEmails:        o.AllowedEmails,
			GroupsClaim:          o.GroupsClaim,
			AllowedGroups:        o.AllowedGroups,
		})
	}

	return h
}

// SessionSecret is the key session tokens are signed with.
func SessionSecret(cfg *env.Config) string {
	return crypto.DeriveKey(cfg.Auth.JWTSecret, crypto.KeySession)
}

// MinPassword is the fewest characters a password has, MaxPasswordBytes the most bytes, which is all bcrypt reads.
const (
	MinPassword      = 12
	MaxPasswordBytes = 72
)

// CheckPassword refuses a password a person could not sign in with afterwards.
func CheckPassword(password string) error {
	if utf8.RuneCountInString(password) < MinPassword || len(password) > MaxPasswordBytes {
		return fmt.Errorf("a password has at least %d characters and at most %d bytes", MinPassword, MaxPasswordBytes)
	}

	return nil
}

// HashPassword is the stored form of a password. Only the length bcrypt cannot take is refused here, the callers that
// take a new password from a person check it with CheckPassword first.
func HashPassword(password string) (string, error) {
	if len(password) > MaxPasswordBytes {
		return "", fmt.Errorf("a password has at most %d bytes", MaxPasswordBytes)
	}

	h, err := bcrypt.GenerateFromPassword([]byte(password), BcryptCost)
	if err != nil {
		return "", err
	}

	return string(h), nil
}

// Login checks a password and starts a session. The answer carries the token as well as setting the cookie,
// so the CLI can keep it. An account with a second factor gets no session here but a challenge,
// finished at /auth/2fa (see secondfactor.go). The password always comes first, a second factor never stands in for it.
func (h *Handler) Login(c fiber.Ctx) error {
	in, ok, resp := validation.Bind[loginInput](c)
	if !ok {
		return resp
	}

	u, err := h.Runtime.Store.User.Get(c.Context(), in.Email)
	if err != nil {
		return response.Internal(c, err)
	}

	// The same answer whichever half was wrong, and a compare against a fixed hash when the account
	// is missing so the timing matches.
	hash := dummyHash()
	if u != nil && u.PasswordHash != "" {
		hash = u.PasswordHash
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)); err != nil || u == nil || u.PasswordHash == "" {
		return response.Unauthorized(c, "invalid email or password")
	}

	// The same answer as a wrong password: a disabled account's password is not for checking from outside.
	if u.Disabled {
		h.Runtime.Log.Info("sign-in refused, account disabled", "email", u.Email)

		return response.Unauthorized(c, "invalid email or password")
	}

	if !u.ManagesOwnCredentials() {
		return response.Forbidden(c, "this account signs in through the identity provider")
	}

	if u.HasSecondFactor() {
		ch, err := h.challenge(c, u, "password")
		if err != nil {
			return response.Internal(c, err)
		}

		return response.Success(c, LoginResponse{SecondFactor: ch})
	}

	return h.signIn(c, u, "password")
}

// signIn opens the session once every factor is in and answers the way Login does.
func (h *Handler) signIn(c fiber.Ctx, u *usermodel.User, via string) error {
	sess, err := h.signedIn(c, u, via)
	if err != nil {
		return response.Internal(c, err)
	}

	return response.Success(c, LoginResponse{ExpiresAt: sess.ExpiresAt, User: u})
}

// signedIn opens the console session of an account whose every factor is in and records the sign-in.
func (h *Handler) signedIn(c fiber.Ctx, u *usermodel.User, via string) (*sessmodel.Session, error) {
	sess, err := h.startSession(c, u)
	if err != nil {
		return nil, err
	}

	h.touchLastLogin(c, u)
	h.Runtime.Log.Info("signed in", "user", u.ID, "email", u.Email, "session", sess.ID, "via", via)

	return sess, nil
}

func (h *Handler) touchLastLogin(c fiber.Ctx, u *usermodel.User) {
	now := time.Now().UTC()
	u.LastLoginAt = &now
	if err := h.Runtime.Store.User.TouchLastLogin(c.Context(), u.ID, now); err != nil {
		h.Runtime.Log.Warn("last login not recorded", "user", u.ID, "err", err)
	}
}

// dummyHash is a bcrypt hash of nothing in particular, compared against when the account does not exist so a missing
// email takes as long as a wrong password. Made on first sign-in, not at start.
var dummyHash = sync.OnceValue(func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("pkgyard-no-such-account"), BcryptCost)

	return string(h)
})

// startSession opens a console session. Its token goes into the cookie alone, the CLI gets one from CLIToken.
func (h *Handler) startSession(c fiber.Ctx, u *usermodel.User) (*sessmodel.Session, error) {
	tok, sess, err := h.newSession(c, u, c.Get(fiber.HeaderUserAgent), h.Runtime.Config.Auth.ConsoleSessionTTL, false)
	if err != nil {
		return nil, err
	}

	c.Cookie(h.cookie(SessionCookie(h.Runtime.Config), tok, "/", fiber.CookieSameSiteLaxMode, sess.ExpiresAt))

	// The audit trail names who signed in, the request had no session.
	domain.SetRequestContext(c, &domain.RequestContext{User: u, SessionID: sess.ID})

	return sess, nil
}

// newSession records a session for u and signs its token, without touching cookies.
func (h *Handler) newSession(c fiber.Ctx, u *usermodel.User, agent string, ttl time.Duration, cli bool) (string, *sessmodel.Session, error) {
	now := time.Now().UTC()
	sess := &sessmodel.Session{
		ID:         ids.New(),
		UserID:     u.ID,
		UserAgent:  text.Cut(agent, MaxUserAgent),
		IP:         c.IP(),
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(ttl),
	}
	if err := h.Runtime.Store.Session.Put(c.Context(), sess); err != nil {
		return "", nil, err
	}

	tok, err := authenticator.CreateToken(SessionSecret(h.Runtime.Config), u.ID, u.Email, sess.ID, ttl, cli)
	if err != nil {
		return "", nil, err
	}

	return tok, sess, nil
}

// secure marks cookies Secure when the console is served over https.
func (h *Handler) secure() bool {
	return SecureConsole(h.Runtime.Config)
}

// Logout revokes the current session and clears the cookie.
func (h *Handler) Logout(c fiber.Ctx) error {
	rc := domain.GetRequestContext(c)
	if rc != nil && rc.User != nil {
		if _, err := h.Runtime.Store.Session.Revoke(c.Context(), rc.User.ID, rc.SessionID); err != nil {
			return response.Internal(c, err)
		}
	}

	c.Cookie(h.cleared(SessionCookie(h.Runtime.Config), "/", fiber.CookieSameSiteLaxMode))

	return response.NoContent(c)
}

// Me answers who is calling.
func (h *Handler) Me(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	out := MeResponse{User: rc.User, SessionID: rc.SessionID, SecondFactorRequired: h.owesSecondFactor(rc.User)}
	if rc.User.HasSecondFactor() {
		n, err := h.Runtime.Store.User.RemainingRecoveryCodes(c.Context(), rc.User.ID)
		if err != nil {
			return response.Internal(c, err)
		}

		out.RecoveryCodes = &n
	}

	projects, err := h.access(c.Context(), rc.User)
	if err != nil {
		return response.Internal(c, err)
	}

	out.Projects = projects

	return response.Success(c, out)
}

// ChangePassword sets the caller's own password after checking the current one, and ends every other session.
func (h *Handler) ChangePassword(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	if !rc.User.ManagesOwnCredentials() {
		return response.Forbidden(c, "this account signs in through the identity provider, change the password there")
	}

	in, ok, resp := validation.Bind[changePasswordInput](c)
	if !ok {
		return resp
	}

	if !h.passwordMatches(rc.User, in.Current) {
		return response.Forbidden(c, "current password is wrong")
	}

	if err := CheckPassword(in.New); err != nil {
		return response.BadRequest(c, err.Error())
	}

	hash, err := HashPassword(in.New)
	if err != nil {
		return response.Internal(c, err)
	}

	rc.User.PasswordHash = hash
	if err := h.Runtime.Store.User.SetPassword(c.Context(), rc.User.ID, hash); err != nil {
		return response.Internal(c, err)
	}

	if _, err := h.Runtime.Store.Session.RevokeAll(c.Context(), rc.User.ID); err != nil {
		return response.Internal(c, err)
	}

	// Re-issue the caller's session so they stay signed in here.
	if _, err := h.startSession(c, rc.User); err != nil {
		return response.Internal(c, err)
	}

	return response.NoContent(c)
}

// ListSessions returns the caller's live sessions.
func (h *Handler) ListSessions(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	sessions, err := h.Runtime.Store.Session.ListForUser(c.Context(), rc.User.ID, time.Now().UTC())
	if err != nil {
		return response.Internal(c, err)
	}

	for _, s := range sessions {
		s.Current = s.ID == rc.SessionID
	}

	return response.Success(c, SessionListResponse{Sessions: sessions})
}

// RevokeSession ends one of the caller's sessions.
func (h *Handler) RevokeSession(c fiber.Ctx) error {
	rc, err := domain.Caller(c)
	if err != nil {
		return err
	}

	ok, err := h.Runtime.Store.Session.Revoke(c.Context(), rc.User.ID, c.Params("id"))
	if err != nil {
		return response.Internal(c, err)
	}

	if !ok {
		return response.NotFound(c, "session not found")
	}

	return response.NoContent(c)
}

// MaxUserAgent is how much of the User-Agent header a session row keeps.
const MaxUserAgent = 400

// access lists the projects a user reaches, every one for an administrator.
func (h *Handler) access(ctx context.Context, u *usermodel.User) ([]projectmodel.Access, error) {
	if !u.IsAdmin() {
		return h.Runtime.Store.Project.Access(ctx, u.ID)
	}

	all, err := h.Runtime.Store.Project.List(ctx, "")
	if err != nil {
		return nil, err
	}

	out := make([]projectmodel.Access, 0, len(all))
	for _, p := range all {
		out = append(out, projectmodel.Access{ProjectID: p.ID, Name: p.Name, Owner: true, Permissions: []string{permission.All}})
	}

	return out, nil
}
