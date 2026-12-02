package server

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// What an administrator reads in the trail: who did what to which object, and how it ended.
// The request itself, method, path and body, stays beside it as the detail.

// act describes a route: the verb phrase, and what kind of object its :id names, so the entry
// carries a hostname or a name, never an id.
type act struct {
	verb string
	kind string

	// bare keeps no request body: the steps of signing in and of adding a factor carry passwords,
	// codes and WebAuthn ceremonies, nothing an administrator reads, and the sentence says it all.
	bare bool
}

// What the object of an act is, which decides how the sentence names it: an object the request creates, or what the
// route's :id points at.
const (
	kindNew            = "new"
	kindUser           = "user"
	kindProject        = "project"
	kindServiceAccount = "service-account"
	kindMember         = "member"
	kindRole           = "role"
	kindRepo           = "repo"
	kindPackage        = "package"
	kindKey            = "key"
	kindToken          = "token"
	kindWebhook        = "webhook"
	kindServedRepo     = "served-repo"
)

// actions is every audited route. A write route missing here is recorded by its method and path,
// which TestEveryWriteRouteIsDescribed refuses.
var actions = map[string]act{
	"POST /app/api/auth/login":                         {verb: "signed in"},
	"POST /app/api/auth/2fa":                           {verb: "finished signing in with a code", bare: true},
	"POST /app/api/auth/2fa/passkey/finish":            {verb: "finished signing in with a passkey", bare: true},
	"POST /app/api/auth/logout":                        {verb: "signed out"},
	"POST /app/api/auth/password":                      {verb: "changed their password", bare: true},
	"DELETE /app/api/auth/sessions/:id":                {verb: "signed out a session"},
	"POST /app/api/auth/cli-token":                     {verb: "made a CLI token", bare: true},
	"POST /app/api/auth/totp/setup":                    {verb: "started setting up an authenticator", bare: true},
	"POST /app/api/auth/totp/enable":                   {verb: "turned on the authenticator", bare: true},
	"POST /app/api/auth/totp/disable":                  {verb: "removed the authenticator", bare: true},
	"POST /app/api/auth/recovery-codes":                {verb: "made new recovery codes", bare: true},
	"POST /app/api/auth/passkeys/begin":                {verb: "started adding a passkey", bare: true},
	"POST /app/api/auth/passkeys/finish":               {verb: "added a passkey", bare: true},
	"PATCH /app/api/auth/passkeys/:id":                 {verb: "renamed a passkey"},
	"DELETE /app/api/auth/passkeys/:id":                {verb: "removed a passkey", bare: true},
	"POST /api/v1/users":                               {verb: "created account", kind: kindNew},
	"POST /api/v1/projects":                            {verb: "created project", kind: kindNew},
	"PATCH /api/v1/projects/:id":                       {verb: "changed project", kind: kindProject},
	"DELETE /api/v1/projects/:id":                      {verb: "deleted project", kind: kindProject},
	"POST /api/v1/project/roles":                       {verb: "created role", kind: kindNew},
	"PATCH /api/v1/project/roles/:id":                  {verb: "changed role", kind: kindRole},
	"DELETE /api/v1/project/roles/:id":                 {verb: "deleted role", kind: kindRole},
	"PUT /api/v1/project/members/:user":                {verb: "set the membership of", kind: kindMember},
	"DELETE /api/v1/project/members/:user":             {verb: "removed from the project", kind: kindMember},
	"POST /api/v1/projects/:id/service-accounts":       {verb: "created service account", kind: kindNew},
	"PATCH /api/v1/projects/:id/service-accounts/:sa":  {verb: "changed service account", kind: kindServiceAccount},
	"DELETE /api/v1/projects/:id/service-accounts/:sa": {verb: "deleted service account", kind: kindServiceAccount},
	"POST /api/v1/projects/:id/service-accounts/:sa/tokens": {
		verb: "made a token for service account", kind: kindServiceAccount,
	},
	"DELETE /api/v1/projects/:id/service-accounts/:sa/tokens/:token": {
		verb: "revoked a token of service account", kind: kindServiceAccount,
	},
	"POST /api/v1/repos":                                 {verb: "created repository", kind: kindNew},
	"PATCH /api/v1/repos/:repo":                          {verb: "changed repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo":                         {verb: "deleted repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/packages":                  {verb: "uploaded package", kind: kindNew, bare: true},
	"DELETE /api/v1/repos/:repo/packages/:id":            {verb: "deleted package", kind: kindPackage},
	"POST /api/v1/repos/:repo/publish":                   {verb: "asked to publish repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/promote":                   {verb: "promoted packages in repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/images/tag":              {verb: "removed an image tag in repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/images/manifest":         {verb: "removed an image manifest in repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/images/image":            {verb: "removed an image in repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/sync":                      {verb: "added a sync rule to repository", kind: kindRepo},
	"PATCH /api/v1/repos/:repo/sync/:id":                 {verb: "changed a sync rule of repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/sync/:id":                {verb: "removed a sync rule of repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/sync/:id/run":              {verb: "ran a sync rule of repository", kind: kindRepo},
	"PUT /api/v1/repos/:repo/refresh":                    {verb: "set what is kept fresh of repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/refresh":                 {verb: "stopped keeping fresh repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/refresh/run":               {verb: "refreshed the indexes of repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/cache/file":              {verb: "dropped a cached file of repository", kind: kindRepo},
	"POST /api/v1/system/collect":                        {verb: "collected the stored files nothing names"},
	"DELETE /api/v1/repos/:repo/cache":                   {verb: "cleared the cache of repository", kind: kindRepo},
	"POST /api/v1/repos/:repo/snapshots":                 {verb: "made a snapshot in repository", kind: kindRepo},
	"DELETE /api/v1/repos/:repo/snapshots/:format/:dist": {verb: "deleted a snapshot in repository", kind: kindRepo},
	"POST /api/v1/keys":                                  {verb: "made signing key", kind: kindNew, bare: true},
	"POST /api/v1/tokens":                                {verb: "made access token", kind: kindNew},
	"DELETE /api/v1/tokens/:token":                       {verb: "revoked access token", kind: kindToken},
	"DELETE /api/v1/keys/:key":                           {verb: "deleted signing key", kind: kindKey},
	"POST /api/v1/webhooks":                              {verb: "made webhook", kind: kindNew},
	"PUT /r/:project/:repo/*":                            {verb: "wrote to the npm registry of", kind: kindServedRepo, bare: true},
	"POST /r/:project/:repo/*":                           {verb: "pushed a package to", kind: kindServedRepo, bare: true},
	"POST /v2/*":                                         {verb: "started an image blob upload", bare: true},
	"PATCH /v2/*":                                        {verb: "sent an image blob chunk", bare: true},
	"PUT /v2/*":                                          {verb: "pushed an image manifest", bare: true},
	"DELETE /v2/*":                                       {verb: "removed an image manifest or tag", bare: true},
	"DELETE /r/:project/:repo/*":                         {verb: "removed a version or a tag in", kind: kindServedRepo, bare: true},
	"PATCH /api/v1/webhooks/:webhook":                    {verb: "changed webhook", kind: kindWebhook},
	"DELETE /api/v1/webhooks/:webhook":                   {verb: "deleted webhook", kind: kindWebhook},
	"POST /api/v1/webhooks/:webhook/ping":                {verb: "pinged webhook", kind: kindWebhook},
	"POST /api/v1/webhooks/:webhook/deliveries/:delivery/redeliver": {verb: "sent a delivery again of webhook",
		kind: kindWebhook},
	"PATCH /api/v1/users/:id":  {verb: "changed account", kind: kindUser},
	"DELETE /api/v1/users/:id": {verb: "deleted account", kind: kindUser},
}

// pattern is one audited route with its path split once, params how many of its segments are parameters.
type pattern struct {
	segments []string
	params   int
	act      act
}

// patterns are the audited routes by method, in the order of their keys so a match never depends on the map's.
var patterns = func() map[string][]pattern {
	out := map[string][]pattern{}
	for _, key := range slices.Sorted(maps.Keys(actions)) {
		method, path, _ := strings.Cut(key, " ")
		p := pattern{segments: strings.Split(strings.Trim(path, "/"), "/"), act: actions[key]}
		for _, seg := range p.segments {
			if strings.HasPrefix(seg, ":") {
				p.params++
			}
		}

		out[method] = append(out[method], p)
	}

	return out
}()

// matches reports whether the pattern is for a path of these segments. Literal segments compare without case, as
// Fiber routes them.
func (p *pattern) matches(got []string) bool {
	// A last segment of * takes the rest of the path, one segment or more.
	n := len(p.segments)
	wild := n > 0 && p.segments[n-1] == "*"
	if (!wild && len(got) != n) || (wild && len(got) < n) {
		return false
	}

	for i, want := range p.segments {
		if want == "*" {
			break
		}

		if !strings.HasPrefix(want, ":") && !strings.EqualFold(want, got[i]) {
			return false
		}
	}

	return true
}

// matchAction finds the route a request is for and its parameters. A group middleware runs before Fiber has picked
// the final route, so the table is matched here, segment by segment.
func matchAction(method, path string) (act, map[string]string, bool) {
	got := strings.Split(strings.Trim(path, "/"), "/")
	var best *pattern
	for i := range patterns[method] {
		// A literal segment beats a parameter, /project/roles is not project "roles".
		if p := &patterns[method][i]; p.matches(got) && (best == nil || p.params < best.params) {
			best = p
		}
	}

	if best == nil {
		return act{}, nil, false
	}

	params := map[string]string{}
	for i, seg := range best.segments {
		if name, ok := strings.CutPrefix(seg, ":"); ok {
			params[name] = got[i]
		}
	}

	return best.act, params, true
}

// objectName names what the route's :id points at, read BEFORE the handler so a deleted object is still named.
// Empty when unknown.
func objectName(ctx context.Context, rt *env.Runtime, params map[string]string, kind string) string {
	id := params["id"]
	st := rt.Store
	switch kind {
	case kindUser:
		if u, err := st.User.GetByID(ctx, id); err == nil && u != nil {
			return u.Email
		}
	case kindProject:
		if p, err := st.Project.Get(ctx, id); err == nil && p != nil {
			return p.Name
		}
	case kindServiceAccount:
		return serviceAccountName(ctx, rt, params["id"], params["sa"])
	case kindMember:
		return params["user"]
	case kindRole:
		return shortID(id)
	case kindRepo, kindPackage:
		return repoObjectName(ctx, rt, kind, params)
	case kindToken:
		return params["token"]
	case kindServedRepo:
		return params["project"] + "/" + params["repo"]
	case kindWebhook:
		if ids.Valid(params["webhook"]) {
			if w, _, err := rt.Store.Webhook.Get(ctx, params["webhook"]); err == nil && w != nil {
				return w.Name
			}
		}

		return params["webhook"]
	case kindKey:
		if ids.Valid(params["key"]) {
			if k, err := rt.Store.SigningKey.Get(ctx, params["key"]); err == nil && k != nil {
				return k.Name
			}
		}

		return params["key"]
	}

	return ""
}

// summarize writes the sentence: verb, object and what changed.
func summarize(a act, name string, body, resp map[string]any) string {
	var b strings.Builder
	b.WriteString(a.verb)

	switch a.kind {
	case kindNew:
		if n := createdName(body, resp); n != "" {
			b.WriteString(" " + n)
		}
	default:
		if name != "" {
			b.WriteString(" " + name)
		}
	}

	if ch := changes(a, body); ch != "" {
		b.WriteString(": " + ch)
	}

	return b.String()
}

// skipped keys are the object's identity or the filter, already in the sentence, never a change.
var skipped = []string{"name", "email", "token"}

// changes lists what the body set, in words. Values are shown when they are short and not secret,
// ids become names where they can.
func changes(a act, body map[string]any) string {
	if a.kind == kindNew || strings.HasPrefix(a.verb, "signed") || strings.HasPrefix(a.verb, "finished") {
		return ""
	}

	keys := make([]string, 0, len(body))
	for k := range body {
		if !slices.Contains(skipped, k) {
			keys = append(keys, k)
		}
	}

	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := body[k]
		label := strings.ReplaceAll(strings.TrimSuffix(k, "_id"), "_", " ")
		switch {
		case isSecretField(k):
			parts = append(parts, label)
		case v == true:
			parts = append(parts, label)
		case v == false:
			parts = append(parts, "not "+label)
		default:
			if s := scalar(v); s != "" {
				parts = append(parts, label+" "+s)
			} else {
				parts = append(parts, label)
			}
		}
	}

	return strings.Join(parts, ", ")
}

// createdName reads the new object's name from the request, or from the answer when the request
// was not JSON, as a module upload is not.
func createdName(body, resp map[string]any) string {
	for _, m := range []map[string]any{body, firstObject(resp)} {
		for _, k := range []string{"name", "email", "hostname"} {
			if s, ok := m[k].(string); ok && s != "" {
				if v, ok := m["version"].(string); ok && v != "" {
					return s + "@" + v
				}

				return s
			}
		}

		if v, ok := m["version"].(string); ok && v != "" {
			return v
		}
	}

	return ""
}

// firstObject is the one object an answer like {"project": {...}} holds.
func firstObject(resp map[string]any) map[string]any {
	for _, v := range resp {
		if m, ok := v.(map[string]any); ok {
			return m
		}
	}

	return nil
}

// scalar shows a short plain value, empty for anything else.
func scalar(v any) string {
	switch t := v.(type) {
	case bool, int64, float64:
		return fmt.Sprint(t)
	case string:
		if t != "" && len(t) <= 60 {
			return t
		}
	}

	return ""
}

func shortID(id string) string { return text.ShortID(id) }

// outcome is how the request ended, in a word, and the server's reason when it did not succeed.
func outcome(status int, resp map[string]any) (string, string) {
	msg, _ := resp["error"].(string)
	switch {
	case status < 300:
		return "ok", ""
	case status == fiber.StatusUnauthorized || status == fiber.StatusForbidden:
		return "refused", msg
	case status < 500:
		return "rejected", msg
	default:
		return "failed", msg
	}
}

func jsonObject(b []byte) map[string]any {
	m := map[string]any{}
	_ = jsonnum.Unmarshal(b, &m)

	return m
}

// serviceAccountName is the account's name alone, as the sentence that created it says it: the entry's project
// column names the project.
func serviceAccountName(ctx context.Context, rt *env.Runtime, projectRef, ref string) string {
	p, err := project.Find(ctx, rt.Store, projectRef)
	if err != nil || p == nil {
		return ref
	}

	if sa, err := rt.Store.ServiceAccount.Find(ctx, p.ID, ref); err == nil && sa != nil {
		return sa.Name
	}

	return ref
}

func clip(s string, n int) string { return text.CutMark(s, n, "...") }

// repoObjectName names a repository by its name, a package by its name, version and architecture. A ref that
// names nothing is shown as it was sent.
func repoObjectName(ctx context.Context, rt *env.Runtime, kind string, params map[string]string) string {
	if kind == kindRepo {
		ref := params["repo"]
		if ids.Valid(ref) {
			if r, err := rt.Store.Repo.Get(ctx, ref); err == nil && r != nil {
				return r.Name
			}
		}

		return ref
	}

	id := params["id"]
	if ids.Valid(id) {
		if p, err := rt.Store.Package.Get(ctx, id); err == nil && p != nil {
			return p.Name + " " + p.Version + " " + p.Arch
		}
	}

	return shortID(id)
}
