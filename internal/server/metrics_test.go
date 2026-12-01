package server

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
)

// /metrics answers a scraper holding the token, nobody else.
func TestMetricsNeedsTheToken(t *testing.T) {
	app := fiber.New()
	app.Get("/metrics", metricsHandler(&env.Runtime{Config: &env.Config{}}, "scrape-me"))

	for auth, want := range map[string]int{"": 401, "Bearer wrong": 401, "Bearer scrape-me": 200} {
		req := httptest.NewRequest("GET", "/metrics", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}

		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}

		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want || (want == 200 && !strings.Contains(string(body), "pkgyard_up 1")) {
			t.Errorf("%q: %d %s", auth, resp.StatusCode, body)
		}
	}
}
