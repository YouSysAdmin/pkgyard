package eventstream

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
)

// MaxStreamLife recycles a connection so a proxy's idle rules and a stuck socket both resolve on their own.
// The browser reconnects.
const MaxStreamLife = 30 * time.Minute

// keepAlive is how often a comment line goes out on a quiet stream, so an intermediary does
// not decide the connection is dead.
const keepAlive = 25 * time.Second

// Handler serves the stream.
type Handler struct {
	Runtime *env.Runtime
}

// Stream writes events until the client goes away or the stream ages out. Each event is one SSE frame with the type
// as the event name and the eventbus.Event as JSON data.
func (h *Handler) Stream(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, "text/event-stream")
	c.Set(fiber.HeaderCacheControl, "no-cache")
	c.Set("X-Accel-Buffering", "no")

	events, cancel := h.Runtime.Events.Subscribe(64)

	// The fasthttp context ends on server shutdown, the Fiber one never.
	done := c.RequestCtx().Done()
	rc := domain.GetRequestContext(c)

	return c.SendStreamWriter(func(w *bufio.Writer) {
		defer cancel()

		if err := write(w, eventbus.Event{Type: "system.connected", At: time.Now().UTC()}); err != nil {
			return
		}

		ticker := time.NewTicker(keepAlive)
		defer ticker.Stop()

		deadline := time.NewTimer(MaxStreamLife)
		defer deadline.Stop()

		for {
			select {
			case <-done:
				return
			case <-deadline.C:
				return
			case <-ticker.C:
				// The stream outlives the checks its request passed: a sign-out, a revoked session,
				// a disabled account or a lost membership ends it here.
				if rc = h.recheck(rc); rc == nil {
					return
				}

				if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
					return
				}

				if err := w.Flush(); err != nil {
					return
				}
			case e, ok := <-events:
				if !ok {
					return
				}

				if !Receives(rc, e) {
					continue
				}

				if err := write(w, e); err != nil {
					return
				}
			}
		}
	})
}

// recheck reads the caller's session, account and project access again and returns the context to filter with from
// now on, nil when the caller may no longer watch.
func (h *Handler) recheck(rc *domain.RequestContext) *domain.RequestContext {
	if rc == nil || rc.User == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st := h.Runtime.Store
	if live, err := st.Session.Live(ctx, rc.SessionID, rc.User.ID, time.Now().UTC()); err != nil || !live {
		return nil
	}

	u, err := st.User.GetByID(ctx, rc.User.ID)
	if err != nil || u == nil || u.Disabled {
		return nil
	}

	next := *rc
	next.User = u

	// An administrator keeps the project it chose, or every project. A member is resolved in its project again,
	// and one demoted while watching every project has no project to fall back on.
	ref := ""
	if !u.IsAdmin() {
		if rc.Project == nil {
			return nil
		}

		ref = rc.Project.ID
	}

	if ok, err := project.ContextFor(ctx, st, &next, ref); err != nil || !ok {
		return nil
	}

	return &next
}

func write(w *bufio.Writer, e eventbus.Event) error {
	data, err := response.Marshal(e)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, data); err != nil {
		return err
	}

	return w.Flush()
}

// Receives reports whether the caller is told of an event: one about its own account, or one of its project of a kind
// its role reads. An event of no project goes to administrators only, and an administrator over every project
// gets every event of a project.
func Receives(rc *domain.RequestContext, e eventbus.Event) bool {
	if rc == nil || rc.User == nil {
		return false
	}

	if e.UserID != "" {
		return rc.User.IsAdmin() || rc.User.ID == e.UserID
	}

	if e.ProjectID == "" && !rc.User.IsAdmin() {
		return false
	}

	if p := rc.ProjectID(); p != "" && e.ProjectID != p && e.ProjectID != "" {
		return false
	}

	switch {
	case strings.HasPrefix(e.Type, "package."):
		return rc.Can(permission.ResourcePackages, permission.ActionRead)
	default:
		return rc.Can(permission.ResourceRepos, permission.ActionRead)
	}
}
