// Package paging reads the limit and offset query parameters every list endpoint accepts,
// clamped once here rather than in each handler.
package paging

import "github.com/gofiber/fiber/v3"

// DefaultLimit and MaxLimit apply when a caller does not ask for a window.
// MaxLimit is the ceiling a caller cannot raise.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Page is a resolved, already clamped window.
type Page struct {
	Limit  int
	Offset int
}

// From reads limit and offset from the query string.
func From(c fiber.Ctx) Page {
	limit := fiber.Query[int](c, "limit", DefaultLimit)
	if limit < 1 {
		limit = DefaultLimit
	}

	limit = min(limit, MaxLimit)
	offset := max(fiber.Query[int](c, "offset", 0), 0)

	return Page{Limit: limit, Offset: offset}
}
