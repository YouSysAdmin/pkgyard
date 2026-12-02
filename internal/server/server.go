// Package server is the HTTP edge: the Fiber app, its middleware and the route table.
// Domain logic lives in internal/domain/<thing>.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	slogfiber "github.com/samber/slog-fiber"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/core/validation"
)

// Server is the HTTP listener and the routes mounted on it.
type Server struct {
	app *fiber.App
	rt  *env.Runtime
}

// New builds the Fiber app.
func New(rt *env.Runtime) *Server {
	// A JSON body is bounded by limits.json_body where it is read, a package by limits.upload.
	validation.MaxBody = rt.Config.Limits.JSONBodyBytes()
	app := fiber.New(fiber.Config{
		// A body past BodyLimit is handed over as a stream instead of refused: a package upload is spooled to disk
		// from it, every other route reads it whole through boundBody.
		BodyLimit:         bufferedBody,
		StreamRequestBody: true,
		ReadTimeout:       rt.Config.Server.ReadTimeout,
		// fasthttp sets the write deadline once per response, so it bounds a whole download or event stream:
		// the same bound as an upload, and an event stream the browser reopens.
		WriteTimeout:   rt.Config.Server.ReadTimeout,
		IdleTimeout:    75 * time.Second,
		ReadBufferSize: 8 * 1024,
		ErrorHandler:   errorHandler,
		JSONEncoder:    response.Marshal,
		JSONDecoder:    response.Unmarshal,
		AppName:        "pkgyard",

		// Behind a load balancer the client is in its header, but only a listed proxy is believed.
		TrustProxy:       len(rt.Config.Server.TrustedProxies) > 0,
		TrustProxyConfig: fiber.TrustProxyConfig{Proxies: rt.Config.Server.TrustedProxies},
		ProxyHeader:      proxyHeader(rt.Config.Server.TrustedProxies),

		// X-Forwarded-For is a list, the first valid address is the client.
		EnableIPValidation: true,
	})

	app.Use(recoverPanics)
	app.Use(securityHeaders)
	app.Use(boundBody)
	app.Use(slogfiber.NewWithConfig(rt.Log, slogfiber.Config{
		DefaultLevel:     slog.LevelInfo,
		ClientErrorLevel: slog.LevelWarn,
		ServerErrorLevel: slog.LevelError,
		WithRequestID:    true,
		// The logger reads the response body for its size, which for a streamed body (the event stream)
		// means draining the stream into memory until it ends. Such a response is not logged.
		Filters: []slogfiber.Filter{func(c fiber.Ctx) bool { return !c.Response().IsBodyStream() }},
	}))

	registerRoutes(app, rt)

	return &Server{app: app, rt: rt}
}

// Start listens until the listener fails or Shutdown is called.
func (s *Server) Start(addr string, tlsConfig *tls.Config) error {
	s.rt.Log.Info("http listener open", "addr", addr, "tls", s.rt.Config.Server.TLS.Mode)

	return s.app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true, TLSConfig: tlsConfig})
}

// Shutdown drains in-flight requests.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.app.ShutdownWithContext(ctx)
}

// App exposes the router for tests.
func (s *Server) App() *fiber.App { return s.app }

// errorStatus is the status and message the error handler answers err with, a Fiber error as it says and anything
// else as response.Internal does.
func errorStatus(err error) (int, string) {
	fe, ok := errors.AsType[*fiber.Error](err)
	if !ok {
		return response.Status(err), ""
	}

	if fe.Code == fiber.StatusNotFound {
		return fe.Code, "not found"
	}

	return fe.Code, fe.Message
}

// errorHandler answers every error a handler returns, and Fiber's own 404, in the JSON envelope. It returns nil once
// the answer is written: the request logger calls it too and turns anything else into a 500.
func errorHandler(c fiber.Ctx, err error) error {
	if errors.Is(err, response.ErrWritten) {
		return nil
	}

	if _, ok := errors.AsType[*fiber.Error](err); ok {
		code, msg := errorStatus(err)
		err = response.Coded(c, code, msg)
	} else {
		err = response.Internal(c, err)
	}

	if errors.Is(err, response.ErrWritten) {
		return nil
	}

	return err
}

// recoverPanics turns a panic into a 500 with a stack in the log.
func recoverPanics(c fiber.Ctx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("handler panic", "panic", fmt.Sprint(r), "path", c.Path(), "stack", string(debug.Stack()))
			err = response.Internal(c, nil)
		}
	}()

	return c.Next()
}

func securityHeaders(c fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Frame-Options", "DENY")
	c.Set("Referrer-Policy", "same-origin")
	c.Set("Cache-Control", "no-store")

	return c.Next()
}

// bufferedBody is the largest body the listener reads before the handler runs, a larger one arrives as a stream.
const bufferedBody = 4 << 20

// boundBody reads a streamed body whole for every route but a package upload, refusing one past env.MaxHTTPBody,
// so a handler that reads c.Body() never takes an unbounded body into memory.
func boundBody(c fiber.Ctx) error {
	req := c.Request()
	if !req.IsBodyStream() || isUpload(c) {
		return c.Next()
	}

	data, err := io.ReadAll(io.LimitReader(req.BodyStream(), env.MaxHTTPBody+1))
	if err != nil {
		return response.BadRequest(c, "the request body could not be read")
	}

	if len(data) > env.MaxHTTPBody {
		return response.Coded(c, fiber.StatusRequestEntityTooLarge, "request body is too large")
	}

	req.SetBodyRaw(data)

	return c.Next()
}

// isUpload is a package upload, POST /api/v1/repos/<repo>/packages, which spools its body itself.
func isUpload(c fiber.Ctx) bool {
	// Fiber routes without case, so the literal segments are compared the same way.
	parts := strings.Split(strings.Trim(strings.ToLower(c.Path()), "/"), "/")

	// npm publish, its tarball in the JSON body, is read by the npm handler under its own limit. Which repository
	// is an npm one is not known here, any write under /r is left to the handler that takes it.
	if (c.Method() == fiber.MethodPut || c.Method() == fiber.MethodPost) && len(parts) >= 4 && parts[0] == "r" {
		return true
	}

	// A registry's blob is streamed into the blob store, whatever the method sends it.
	if parts[0] == "v2" && c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		return true
	}

	return c.Method() == fiber.MethodPost && len(parts) == 5 && parts[0] == "api" && parts[1] == "v1" &&
		parts[2] == "repos" && parts[4] == "packages"
}

// proxyHeader is where the client address is, only with proxies set.
func proxyHeader(proxies []string) string {
	if len(proxies) == 0 {
		return ""
	}

	return fiber.HeaderXForwardedFor
}
