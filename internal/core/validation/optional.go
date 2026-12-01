package validation

import "github.com/gofiber/fiber/v3"

// BindOptional is Bind for a route whose body may be left out: a request without one gets def, any other body is
// read and checked as Bind does it. The caller returns resp when ok is false.
func BindOptional[T any](c fiber.Ctx, def T) (in T, ok bool, resp error) {
	if len(c.Body()) == 0 {
		return def, true, nil
	}

	return Bind[T](c)
}
