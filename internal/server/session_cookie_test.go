package server

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// The session cookie is read under the name of the console's scheme only, and a request carrying it twice, one of
// them set by another host under the same parent domain, is refused rather than resolved to either value.
func TestSessionCookieNameAndDuplicate(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		header  string
		bearer  string
		raw     string
		ok      bool
		refusal string
	}{
		{"https host cookie", "https://pkgyard.example.com", "__Host-pkgyard_session=tok", "", "tok", true, ""},
		{"https old name ignored", "https://pkgyard.example.com", "pkgyard_session=tok", "", "", true, "authentication required"},
		{"https duplicate", "https://pkgyard.example.com", "__Host-pkgyard_session=planted; __Host-pkgyard_session=tok", "", "",
			false, "session cookie sent more than once"},
		{"http cookie", "http://localhost:3000", "pkgyard_session=tok", "", "tok", true, ""},
		{"http duplicate", "http://localhost:3000", "pkgyard_session=planted; pkgyard_session=tok", "", "", false,
			"session cookie sent more than once"},
		{"bearer first", "https://pkgyard.example.com", "", "tok", "tok", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &env.Config{}
			cfg.Server.PublicURL = tc.url
			cfg.Auth.JWTSecret = "test-secret-test-secret-test-secret-0"
			rt := &env.Runtime{Config: cfg}

			app := fiber.New()
			app.Get("/", func(c fiber.Ctx) error {
				raw, _, ok := credential(cfg, c)
				if raw != tc.raw || ok != tc.ok {
					t.Errorf("credential = %q %v, want %q %v", raw, ok, tc.raw, tc.ok)
				}

				// A refusal is decided before the token or the store is consulted.
				if tc.refusal != "" {
					if _, refusal, err := resolveSession(rt, "secret", c, false); refusal != tc.refusal || err != nil {
						t.Errorf("refusal = %q %v, want %q", refusal, err, tc.refusal)
					}
				}

				return c.SendStatus(fiber.StatusNoContent)
			})

			req := httptest.NewRequest("GET", "/", nil)
			if tc.header != "" {
				req.Header.Set("Cookie", tc.header)
			}

			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}

			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}

			_ = res.Body.Close()
		})
	}
}
