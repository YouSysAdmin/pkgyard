package validation

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/response"
)

type nameInput struct {
	Name string `json:"name" validate:"required,max=64"`
}

func bindStatus(t *testing.T, body string) int {
	t.Helper()
	app := fiber.New()
	app.Post("/", func(c fiber.Ctx) error {
		if _, ok, resp := Bind[nameInput](c); !ok {
			// The app-wide error handler drops ErrWritten, a bare app here does the same.
			if errors.Is(resp, response.ErrWritten) {
				return nil
			}

			return resp
		}

		return c.SendStatus(fiber.StatusNoContent)
	})

	req := httptest.NewRequest(fiber.MethodPost, "/", strings.NewReader(body))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode
}

// A body past MaxBody is refused before it is parsed, a field past its bounds by the tag.
func TestBindBounds(t *testing.T) {
	old := MaxBody
	MaxBody = 256
	t.Cleanup(func() { MaxBody = old })

	if got := bindStatus(t, `{"name":"web"}`); got != fiber.StatusNoContent {
		t.Fatalf("a small body: %d", got)
	}

	if got := bindStatus(t, `{"name":"web","pad":"`+strings.Repeat("x", 300)+`"}`); got != fiber.StatusRequestEntityTooLarge {
		t.Fatalf("a large body: %d", got)
	}

	if got := bindStatus(t, `{"name":"`+strings.Repeat("a", 70)+`"}`); got != fiber.StatusBadRequest {
		t.Fatalf("a long name: %d", got)
	}
}

type rulesInput struct {
	Name       string   `json:"name" validate:"required"`
	AccountIDs []string `json:"account_ids" validate:"required,min=1,dive,len=12,numeric"`
}

// A refusal reads as a sentence naming the field as words, an entry of a list by its number.
func TestHumanizeWords(t *testing.T) {
	err := V().Struct(rulesInput{AccountIDs: []string{"123"}})
	got := map[string]string{}
	for _, f := range Humanize(err) {
		got[f.Field] = f.Message
	}

	if got["name"] != "Name is required" {
		t.Errorf("name: %q", got["name"])
	}

	if got["account_ids[0]"] != "Account ids entry 1 must be exactly 12 characters" {
		t.Errorf("account id: %q", got["account_ids[0]"])
	}
}
