package server

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/eventstream"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
)

// The event stream reaches the client while it runs, through the whole middleware stack, request logger included.
// The logger once read the streamed body to its end, so the client got nothing for 30 minutes.
func TestEventStreamIsLiveBehindTheLogger(t *testing.T) {
	cfg, err := env.Load("")
	if err != nil {
		t.Fatal(err)
	}

	rt := &env.Runtime{Config: cfg, Log: slog.New(slog.DiscardHandler), Events: eventbus.New(), Store: &store.Store{}}
	app := New(rt).app
	h := &eventstream.Handler{Runtime: rt}
	app.Get("/test/events", func(c fiber.Ctx) error {
		domain.SetRequestContext(c, &domain.RequestContext{
			Project:     &projectmodel.Project{ID: "p1"},
			Permissions: permission.NewSet(permission.Of(permission.ResourceRepos, permission.ActionRead)),
		})

		return c.Next()
	}, h.Stream)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	defer func() { _ = app.ShutdownWithTimeout(time.Second) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = conn.Close() }()

	_, _ = io.WriteString(conn, "GET /test/events HTTP/1.1\r\nHost: x\r\nAccept: text/event-stream\r\n\r\n")
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("no system.connected frame before %v", err)
		}

		if strings.Contains(line, "system.connected") {
			return
		}
	}
}
