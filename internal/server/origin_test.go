package server

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// A sign-in posted by another site is refused, the console and the CLI (no browser headers) get through.
func TestSignInRefusesCrossSite(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Post("/login", requireSameOrigin, func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })

	cases := []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{"cli", nil, 204},
		{"console", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"}, 204},
		{"cross site fetch", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"cross site form, old browser", map[string]string{"Origin": "https://evil.test"}, 403},
		{"same host, old browser", map[string]string{"Origin": "http://example.com"}, 204},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://example.com/login", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}

			_ = resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}
		})
	}
}

// The CLI token stays out of reach of an account owing a second factor however the path is spelled.
func TestEnrolPathKeepsCLITokenOut(t *testing.T) {
	for _, p := range []string{"/app/api/auth/cli-token", "/app/api/auth/cli-token/", "/app/api/auth/CLI-TOKEN", "/app/api/auth//cli-token//"} {
		if enrolPath(p) {
			t.Errorf("%s reached as an enrolment path", p)
		}
	}

	for _, p := range []string{"/app/api/auth/me", "/app/api/auth/totp/setup", "/app/api/auth/passkeys/begin"} {
		if !enrolPath(p) {
			t.Errorf("%s refused as an enrolment path", p)
		}
	}
}
