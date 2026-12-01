package auth

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	coreoidc "github.com/yousysadmin/pkgyard/internal/core/oidc"
	corepasskey "github.com/yousysadmin/pkgyard/internal/core/passkey"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

func cookieHandler(publicURL string, log *slog.Logger) *Handler {
	cfg := &env.Config{}
	cfg.Server.PublicURL = publicURL
	cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	return &Handler{Runtime: &env.Runtime{Config: cfg, Log: log}}
}

// serve runs fn as the handler of one request carrying the raw Cookie header and returns the cookies it set.
func serve(t *testing.T, fn fiber.Handler, cookie string) (int, map[string]*http.Cookie) {
	t.Helper()
	app := fiber.New()
	app.All("/*", fn)
	req := httptest.NewRequest("GET", "/app/api/auth/x", nil)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = res.Body.Close()
	set := map[string]*http.Cookie{}
	for _, ck := range res.Cookies() {
		set[ck.Name] = ck
	}

	return res.StatusCode, set
}

// Under an https console every cookie is __Host-: Secure, at Path=/, without a Domain. A plain http console keeps
// the bare names and paths.
func TestConsoleCookiesTakeHostPrefixOverHTTPS(t *testing.T) {
	cases := []struct {
		url     string
		prefix  string
		secure  bool
		pending string
		state   string
	}{
		{"https://pkgyard.example.com", "__Host-", true, "/", "/"},
		{"http://localhost:3000", "", false, "/app/api/auth", "/app/api/auth/oidc"},
	}
	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			h := cookieHandler(tc.url, nil)
			_, set := serve(t, func(c fiber.Ctx) error {
				if _, err := h.challenge(c, &usermodel.User{ID: "u-1"}, "password"); err != nil {
					return err
				}

				if err := h.setCeremony(c, passkeyLoginCookie, &corepasskey.SessionData{Challenge: "abc"}); err != nil {
					return err
				}

				c.Cookie(h.stateCookie("state", coreoidc.StateTTL))

				return c.SendStatus(fiber.StatusNoContent)
			}, "")

			want := map[string]string{
				tc.prefix + PendingCookie:        tc.pending,
				tc.prefix + passkeyLoginCookie:   tc.pending,
				tc.prefix + coreoidc.StateCookie: tc.state,
			}
			for name, path := range want {
				ck := set[name]
				if ck == nil {
					t.Fatalf("%s not set, got %v", name, set)
				}

				if ck.Secure != tc.secure || ck.Path != path || ck.Domain != "" || !ck.HttpOnly {
					t.Errorf("%s: secure=%v path=%q domain=%q httponly=%v", name, ck.Secure, ck.Path, ck.Domain, ck.HttpOnly)
				}
			}

			if got := SessionCookie(h.Runtime.Config); got != tc.prefix+CookieName {
				t.Errorf("session cookie name = %q", got)
			}
		})
	}
}

// A cookie name sent twice is refused, whichever value comes first.
func TestReadCookieRefusesDuplicate(t *testing.T) {
	cases := []struct {
		header string
		value  string
		ok     bool
	}{
		{"", "", true},
		{"a=1", "1", true},
		{"other=2; a=1", "1", true},
		{"a=1; a=2", "", false},
		{"a=2; b=0; a=1", "", false},
	}
	for _, tc := range cases {
		var (
			value string
			ok    bool
		)
		serve(t, func(c fiber.Ctx) error {
			value, ok = ReadCookie(c, "a")

			return c.SendStatus(fiber.StatusNoContent)
		}, tc.header)
		if value != tc.value || ok != tc.ok {
			t.Errorf("%q: got %q %v, want %q %v", tc.header, value, ok, tc.value, tc.ok)
		}
	}
}

// A second-factor challenge, a passkey ceremony or a single sign-on state sent twice is refused before it is opened.
func TestDuplicateCeremonyCookiesRefused(t *testing.T) {
	var logs bytes.Buffer
	h := cookieHandler("https://pkgyard.example.com", slog.New(slog.NewTextHandler(&logs, nil)))
	h.OIDC = coreoidc.New(coreoidc.Config{Issuer: "https://idp.invalid"})

	// A real challenge, so only the duplicate can be the reason for the refusal.
	_, set := serve(t, func(c fiber.Ctx) error {
		if _, err := h.challenge(c, &usermodel.User{ID: "u-1"}, "password"); err != nil {
			return err
		}

		return h.setCeremony(c, passkeyLoginCookie, &corepasskey.SessionData{Challenge: "abc"})
	}, "")
	pending := set[hostPrefix+PendingCookie].Value
	ceremony := set[hostPrefix+passkeyLoginCookie].Value

	serve(t, func(c fiber.Ctx) error {
		if _, _, err := h.pendingUser(c); !errors.Is(err, errNoPending) {
			t.Errorf("duplicate challenge: err = %v", err)
		}

		if _, err := h.takeCeremony(c, passkeyLoginCookie); err == nil || !strings.Contains(err.Error(), "no ceremony") {
			t.Errorf("duplicate ceremony: err = %v", err)
		}

		return c.SendStatus(fiber.StatusNoContent)
	}, "__Host-pkgyard_second_factor="+pending+"; __Host-pkgyard_second_factor=planted; "+
		"__Host-pkgyard_passkey_login=planted; __Host-pkgyard_passkey_login="+ceremony)

	status, _ := serve(t, h.OIDCCallback, "__Host-pkgyard_oidc_state=planted; __Host-pkgyard_oidc_state=mine")
	if status != fiber.StatusFound || !strings.Contains(logs.String(), "sent more than once") {
		t.Errorf("duplicate state: %d, log %q", status, logs.String())
	}
}
