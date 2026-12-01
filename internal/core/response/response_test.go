package response

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// A refusal must stop its caller: a helper that answered returns ErrWritten, never nil,
// and Internal does not overwrite it.
func TestRefusalStopsTheCaller(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		if errors.Is(err, ErrWritten) {
			return nil
		}

		return Internal(c, err)
	}})

	load := func(c fiber.Ctx) (string, error) { return "", NotFound(c, "gone") }
	app.Get("/", func(c fiber.Ctx) error {
		v, resp := load(c)
		if resp != nil {
			return Internal(c, resp)
		}

		return Success(c, fiber.Map{"v": v})
	})

	res, err := app.Test(httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatal(err)
	}

	if res.StatusCode != fiber.StatusNotFound {
		t.Fatalf("status = %d, want 404", res.StatusCode)
	}
}
