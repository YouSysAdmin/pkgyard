package server

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/response"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/audit"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
	auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"
)

// maxAuditBody bounds what of a request body the trail keeps.
const maxAuditBody = 4 << 10

// auditLog records every write after its handler answered. Reads are not recorded, they would drown the trail.
// The body is kept with its secret fields masked so a change can be reconstructed without leaking what it carried.
func auditLog(rt *env.Runtime) fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead || c.Method() == fiber.MethodOptions {
			return c.Next()
		}

		// The object is named before the handler, a delete removes it.
		described, params, known := matchAction(c.Method(), c.Path())
		name := ""
		if known && described.kind != "" {
			name = objectName(c.Context(), rt, params, described.kind)
		}

		err := c.Next()

		// The app's error handler runs after this middleware, so an error a handler returned is not yet on the
		// response: its status is what the client will get.
		status := c.Response().StatusCode()
		if err != nil && !errors.Is(err, response.ErrWritten) {
			status, _ = errorStatus(err)
		}

		// A write to a repository refused with no caller resolved is a stranger's, whatever the status it got,
		// and anyone can send one as often as they like: recording each would let them grow the trail and bury
		// what matters in it.
		if status >= fiber.StatusBadRequest && repoSurface(c.Path()) {
			if rc := domain.GetRequestContext(c); rc == nil || rc.User == nil {
				return err
			}
		}

		e := &auditmodel.Entry{
			ID:         ids.New(),
			Action:     c.Method() + " " + clip(routePath(c), 512),
			Method:     c.Method(),
			Path:       clip(c.Path(), 512),
			Target:     target(c),
			Status:     status,
			RemoteAddr: c.IP(),
			Detail:     map[string]any{},
		}

		// A bare route's body is never read here: it carries a secret, or a package file streamed past memory.
		if !known || !described.bare {
			e.Detail = auditDetail(c.Body())
		}

		resp := jsonObject(c.Response().Body())
		e.Outcome, e.Error = outcome(e.Status, resp)
		if known {
			e.Summary = summarize(described, name, e.Detail, resp)
		} else {
			e.Summary = c.Method() + " " + c.Path()
		}

		e.Summary = signInSummary(e.Summary, e.Outcome, resp)

		// A passkey is named in the query, its body is the ceremony.
		if n := c.Query("name"); known && described.bare && n != "" {
			e.Summary += " " + clip(n, 60)
		}

		// requireProject ran inside the chain and filled the project in when the request named one.
		if rc := domain.GetRequestContext(c); rc != nil && rc.User != nil {
			e.UserID, e.UserEmail = rc.User.ID, rc.User.Email
			if rc.Project != nil {
				e.ProjectID, e.Project = rc.Project.ID, rc.Project.Name
			}
		} else if email, ok := e.Detail["email"].(string); ok {
			// A sign-in attempt has no session yet, the body says who tried.
			e.UserEmail = email
		}

		audit.Record(c, rt, e)

		return err
	}
}

// signInSummary words the sign-in steps by how they ended: a right password that still owes
// a second factor, or an attempt refused.
func signInSummary(summary, outcome string, resp map[string]any) string {
	if _, pending := resp["second_factor"]; pending {
		return "entered the password, a second factor was asked"
	}

	if outcome != "ok" && strings.HasPrefix(summary, "signed in") {
		return "tried to sign in"
	}

	if outcome != "ok" && strings.HasPrefix(summary, "finished signing in") {
		return "tried to finish signing in" + strings.TrimPrefix(summary, "finished signing in")
	}

	return summary
}

// routePath is the matched route pattern. A request refused by a group middleware never reached its route,
// so the pattern is the group's prefix and the concrete path says more.
func routePath(c fiber.Ctx) string {
	p := c.Route().Path
	if p == "" || !strings.Contains(p, ":") && (p == "/api/v1" || p == "/api/v1/*" || strings.HasSuffix(p, "/*")) {
		return c.Path()
	}

	return p
}

var uuidInPath = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// target is the object id the request named, from the route or, when the route never bound it, from the path.
func target(c fiber.Ctx) string {
	if id := c.Params("id"); id != "" {
		return id
	}

	return uuidInPath.FindString(c.Path())
}

// auditDetail parses a JSON body and masks the fields that hold secrets. Anything else is kept as its size only.
func auditDetail(body []byte) map[string]any {
	if len(body) == 0 {
		return map[string]any{}
	}

	if len(body) > maxAuditBody {
		return map[string]any{"body_bytes": len(body), "truncated": true}
	}

	// jsonnum keeps an integer an integer, encoding/json would store 0 as 0.0 in the jsonb column.
	var m map[string]any
	if err := jsonnum.Unmarshal(body, &m); err != nil {
		return map[string]any{"body_bytes": len(body)}
	}

	maskSecrets(m)

	return m
}

// maskSecrets masks the secret-looking keys at every depth: attributes nest freely and a credential put under
// attrs.db.password is as much a secret as one at the top.
func maskSecrets(m map[string]any) {
	for k, v := range m {
		if v != nil && isSecretField(k) {
			m[k] = "***"

			continue
		}

		switch inner := v.(type) {
		case string:
			m[k] = maskAddress(inner)
		case map[string]any:
			maskSecrets(inner)
		case []any:
			maskList(inner)
		}
	}
}

// maskAddress masks the credentials an address carries, a token alone as the user as much as a password.
func maskAddress(s string) string {
	if !strings.Contains(s, "@") || !strings.Contains(s, "://") {
		return s
	}

	u, err := url.Parse(s)
	if err != nil {
		// What cannot be read as an address may still hold a credential, none of it is kept.
		return "***"
	}

	if u.User == nil {
		return s
	}

	u.User = url.User("***")

	return u.String()
}

// maskList masks inside the dicts a list holds, through lists of lists too.
func maskList(list []any) {
	for i, item := range list {
		switch inner := item.(type) {
		case string:
			list[i] = maskAddress(inner)
		case map[string]any:
			maskSecrets(inner)
		case []any:
			maskList(inner)
		}
	}
}

// isSecretField reports a field whose value is masked in the trail. params may carry a secret, the row keeps them
// with the secret ones masked.
func isSecretField(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"password", "secret", "token", "value", "key", "code", "params"} {
		if strings.Contains(n, s) {
			return true
		}
	}

	return false
}

// repoSurface reports a path of the package surfaces, /r and the registry, where requests come from machines. The
// router matches paths without case, so the prefix is compared the same way.
func repoSurface(path string) bool {
	p := strings.ToLower(path)

	return strings.HasPrefix(p, "/r/") || strings.HasPrefix(p, "/v2/")
}
