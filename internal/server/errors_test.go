package server

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	slogfiber "github.com/samber/slog-fiber"

	"github.com/yousysadmin/pkgyard/internal/core/response"
)

// A refusal keeps its status behind the request logger, which hands the error to the same handler.
func TestRefusalKeepsItsStatusBehindTheLogger(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Use(slogfiber.New(slog.New(slog.DiscardHandler)))
	app.Get("/gone", func(c fiber.Ctx) error { return response.NotFound(c, "gone") })

	for path, want := range map[string]int{"/nope": 404, "/gone": 404} {
		resp, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatal(err)
		}

		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
}
