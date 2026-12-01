package server

import (
	"bytes"
	"context"
	"crypto/subtle"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/metrics"
)

// metricsHandler serves the counters to a scraper holding token, with the gauges read now from the database.
func metricsHandler(rt *env.Runtime, token string) fiber.Handler {
	want := []byte(token)

	return func(c fiber.Ctx) error {
		if got, ok := bearer(c); !ok || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			return c.SendStatus(fiber.StatusUnauthorized)
		}

		gauges := []metrics.Gauge{{Name: "pkgyard_up", Help: "The server answers.",
			Values: map[string]float64{"": 1}}}
		if rt.Store != nil {
			gauges = append(gauges, storeGauges(c.Context(), rt)...)
		}

		var b bytes.Buffer
		metrics.Write(&b, gauges...)
		c.Set(fiber.HeaderContentType, "text/plain; version=0.0.4; charset=utf-8")

		return c.Send(b.Bytes())
	}
}

// storeGauges are what the database says now: repositories, packages and their bytes by format, and the publish
// backlog. A failed read leaves its gauge out rather than the scrape.
func storeGauges(ctx context.Context, rt *env.Runtime) []metrics.Gauge {
	var out []metrics.Gauge
	if repos, err := rt.Store.Repo.List(ctx, ""); err == nil {
		count := map[string]float64{}
		for _, r := range repos {
			count[string(r.Type)]++
		}

		out = append(out, metrics.Gauge{Name: "pkgyard_repositories", Help: "Repositories, by type.", Label: "type",
			Values: count})
	}

	if pkgs, size, err := rt.Store.Package.FormatStats(ctx); err == nil {
		out = append(out,
			metrics.Gauge{Name: "pkgyard_packages", Help: "Packages, by format.", Label: "format", Values: pkgs},
			metrics.Gauge{Name: "pkgyard_package_bytes", Help: "Bytes of package files, by format.", Label: "format", Values: size},
		)
	}

	if waiting, failing, err := rt.Store.Publish.Backlog(ctx); err == nil {
		out = append(out, metrics.Gauge{Name: "pkgyard_publish_backlog",
			Help: "Dists waiting for their index to be built, failing the ones whose last try failed.", Label: "state",
			Values: map[string]float64{"waiting": float64(waiting - failing), "failing": float64(failing)}})
	}

	return out
}
