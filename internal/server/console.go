package server

import (
	"io/fs"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/web"
)

// mountConsole serves the embedded SPA under env.ConsolePath with an index.html fallback
// for every path the router owns.
//
// The fallback does NOT cover /app/assets: a miss there is a 404, not the HTML shell.
// Every view is lazy, an upgrade renames every hash, and a tab left open then asks for a chunk that is gone.
// Answered with the shell at 200 the browser reports a module script failure and the page simply does not switch.
// A 404 is what the router's chunk-reload handler is written against.
func mountConsole(app *fiber.App, console fs.FS) {
	if console == nil {
		return
	}

	index, err := fs.ReadFile(console, "index.html")
	if err != nil {
		return
	}

	app.Use(env.ConsolePath, static.New("", static.Config{
		FS:     console,
		Browse: false,
		// The handler answers a miss itself, see below.
		NotFoundHandler: func(c fiber.Ctx) error {
			if strings.HasPrefix(c.Path(), env.ConsolePath+"/assets/") {
				return c.Status(fiber.StatusNotFound).SendString("not found")
			}

			// The static middleware has set 404 by the time this runs, and the shell is a 200:
			// the router inside it decides what the path means.
			c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
			c.Set(fiber.HeaderCacheControl, "no-store")

			return c.Status(fiber.StatusOK).Send(index)
		},
	}))
}

// consoleFS is the embedded build, nil when none was built into this binary.
// Split out so a test can mount a filesystem it controls.
func consoleFS() fs.FS {
	return web.FS()
}
