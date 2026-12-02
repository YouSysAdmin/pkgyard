package auth

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// hostPrefix is the cookie name prefix a browser accepts only from the host itself, Secure, at Path=/ and without a
// Domain, so no other host under the same parent domain can set a cookie of that name beside ours.
const hostPrefix = "__Host-"

// SecureConsole reports whether server.public_url is https. Console cookies are then Secure and carry the __Host-
// prefix. A plain http console, a dev instance, keeps the bare names and their narrower paths.
func SecureConsole(cfg *env.Config) bool {
	return strings.HasPrefix(strings.ToLower(cfg.Server.PublicURL), "https://")
}

// cookieName is the name base is set and read under for the console's scheme.
func cookieName(cfg *env.Config, base string) string {
	if SecureConsole(cfg) {
		return hostPrefix + base
	}

	return base
}

// cookiePath is path over http and / under https, the only path a __Host- cookie may have.
func cookiePath(cfg *env.Config, path string) string {
	if SecureConsole(cfg) {
		return "/"
	}

	return path
}

// SessionCookie is the name of the session cookie for the console's scheme.
func SessionCookie(cfg *env.Config) string {
	return cookieName(cfg, CookieName)
}

// PendingCookieName is the name of the pending second-factor cookie for the console's scheme.
func PendingCookieName(cfg *env.Config) string {
	return cookieName(cfg, PendingCookie)
}

// ReadCookie returns the value of the cookie name. ok is false when the request carries the name more than once:
// a cookie set for a parent domain or a longer path travels beside ours and the browser does not say which is which.
func ReadCookie(c fiber.Ctx, name string) (string, bool) {
	var (
		value string
		seen  int
	)
	for k, v := range c.Request().Header.Cookies() {
		if string(k) == name {
			seen++
			value = string(v)
		}
	}

	if seen > 1 {
		return "", false
	}

	return value, true
}

// cookie is a console cookie: HTTP only, Secure on an https console, name and path as cookieName and cookiePath gave.
func (h *Handler) cookie(name, value, path, sameSite string, expires time.Time) *fiber.Cookie {
	return &fiber.Cookie{
		Name: name, Value: value, Path: path, Expires: expires,
		HTTPOnly: true, Secure: h.secure(), SameSite: sameSite,
	}
}

// cleared is cookie expired, what drops it from the browser.
func (h *Handler) cleared(name, path, sameSite string) *fiber.Cookie {
	ck := h.cookie(name, "", path, sameSite, time.Unix(0, 0))
	ck.MaxAge = -1

	return ck
}

// stepCookie holds the state of a sign-in or ceremony step between two requests: sent to the auth routes alone and
// never from another site.
func (h *Handler) stepCookie(name, value string, expires time.Time) *fiber.Cookie {
	path := cookiePath(h.Runtime.Config, env.ConsolePath+"/api/auth")

	return h.cookie(name, value, path, fiber.CookieSameSiteStrictMode, expires)
}

// stepCleared removes a cookie stepCookie set.
func (h *Handler) stepCleared(name string) *fiber.Cookie {
	return h.cleared(name, cookiePath(h.Runtime.Config, env.ConsolePath+"/api/auth"), fiber.CookieSameSiteStrictMode)
}
