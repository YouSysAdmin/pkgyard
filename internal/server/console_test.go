package server

import (
	"io"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gofiber/fiber/v3"
)

// The SPA fallback answers every router path with the shell at 200, and a missing asset with a 404 rather than
// the shell, since the browser reports a module script failure when it is handed HTML for a chunk.
func TestConsoleFallbackServesTheShellButNotForAssets(t *testing.T) {
	app := fiber.New()
	mountConsole(app, fstest.MapFS{
		"index.html":      {Data: []byte("<!doctype html><title>shell</title>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	})

	cases := []struct {
		path   string
		status int
		body   string
	}{
		{"/app/", 200, "shell"},
		{"/app/nodes/123", 200, "shell"},
		{"/app/admin/users", 200, "shell"},
		{"/app/assets/app-1.js", 200, "console.log"},
		{"/app/assets/gone-2.js", 404, "not found"},
		{"/app/favicon.svg", 200, "<svg"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest("GET", tc.path, nil))
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = resp.Body.Close() }()

			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d (body %q)", resp.StatusCode, tc.status, body)
			}

			if !contains(string(body), tc.body) {
				t.Fatalf("body = %q, want it to contain %q", body, tc.body)
			}
		})
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}

	return -1
}
