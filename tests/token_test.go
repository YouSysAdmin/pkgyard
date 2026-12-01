package tests

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/blob"
	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// An access token reads its project's private repositories, or the one it is limited to, a write token uploads
// too, and neither reaches anything else: other projects, other repositories, accounts, members, more tokens.
func TestAccessTokens(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.RateLimit.TokenFailuresPerMinute = 3
	store, err := blob.NewFS(t.TempDir())
	must(t, err)
	rt.Blob = store
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}

	p, other := newProject(t, st, "tok"), newProject(t, st, "tok-other")
	owner := member(t, st, a, p, permission.All)
	stranger := member(t, st, a, other, permission.All)
	for _, name := range []string{"stable", "testing"} {
		if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": name}); code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, code, out)
		}
	}

	_, _ = a.call("POST", "/api/v1/repos", stranger, other.ID, map[string]any{"name": "theirs", "visibility": "public"})

	mint := func(body map[string]any) string {
		t.Helper()
		code, out := a.call("POST", "/api/v1/tokens", owner, p.ID, body)
		secret, _ := out["secret"].(string)
		if code != http.StatusCreated || !strings.HasPrefix(secret, tokenmodel.TokenPrefix) {
			t.Fatalf("mint %v: %d %v", body, code, out)
		}

		return secret
	}

	reader := mint(map[string]any{"name": "mirror", "permission": "read"})
	ci := mint(map[string]any{"name": "ci", "permission": "write", "repo": "stable", "expires_in_days": 30})

	code, body := a.raw("GET", "/api/v1/tokens", owner, p.ID, nil)
	if code != http.StatusOK || strings.Contains(string(body), reader) || !strings.Contains(string(body), `"repo":"stable"`) {
		t.Errorf("list: %d %s", code, body)
	}

	// The write token uploads to its repository, under its own name.
	upload := func(token, repo string) (int, []byte) {
		return send(t, srv, "POST", "/api/v1/repos/"+repo+"/packages?dist=bookworm", bytes.NewReader(fixture(t, "hello.deb")),
			map[string]string{"Authorization": "Bearer " + token})
	}

	code, body = upload(ci, "stable")
	if code != http.StatusCreated || !strings.Contains(string(body), `"uploaded_by":"token:`+p.Name+`/ci"`) {
		t.Fatalf("upload with the write token: %d %s", code, body)
	}

	uploaded := string(body)

	if code, _ := upload(ci, "testing"); code != http.StatusNotFound {
		t.Errorf("the write token reached another repository: %d", code)
	}

	if code, _ := upload(reader, "testing"); code != http.StatusForbidden {
		t.Errorf("the read token uploaded: %d", code)
	}

	path := "/apt/pool/main/h/hello-pkgyard/hello-pkgyard_1.2.3~rc1-2_amd64.deb"
	for name, c := range map[string]struct {
		token, url string
		want       int
	}{
		"read token":                      {reader, "/r/" + p.Name + "/stable" + path, http.StatusOK},
		"write token, its repo":           {ci, "/r/" + p.Name + "/stable" + path, http.StatusOK},
		"write token, another repo":       {ci, "/r/" + p.Name + "/testing/key.asc", http.StatusUnauthorized},
		"read token, another project":     {reader, "/r/" + other.Name + "/theirs/key.asc", http.StatusOK},
		"another project's session, mine": {stranger, "/r/" + p.Name + "/stable" + path, http.StatusUnauthorized},
	} {
		if code, _ := send(t, srv, "GET", c.url, nil, map[string]string{"Authorization": basic(c.token)}); code != c.want {
			t.Errorf("%s: %d, want %d", name, code, c.want)
		}
	}

	// A write token deletes nothing, a delete token does.
	cleanup := mint(map[string]any{"name": "cleanup", "permission": "delete", "repo": "stable"})
	_, id, _ := strings.Cut(uploaded, `"id":"`)
	id, _, _ = strings.Cut(id, `"`)
	if code, _ := a.raw("DELETE", "/api/v1/repos/stable/packages/"+id, ci, "", nil); code != http.StatusForbidden {
		t.Errorf("a write token deleted a package: %d", code)
	}

	if code, body := a.raw("DELETE", "/api/v1/repos/stable/packages/"+id, cleanup, "", nil); code != http.StatusNoContent {
		t.Errorf("a delete token deleting a package: %d %s", code, body)
	}

	// Nothing but repositories and packages, and its own project alone.
	for _, c := range []struct {
		method, path, project string
		want                  int
	}{
		{"GET", "/api/v1/project/roles", "", http.StatusForbidden},
		{"GET", "/api/v1/keys", "", http.StatusForbidden},
		{"GET", "/api/v1/repos", other.ID, http.StatusForbidden},
		{"GET", "/api/v1/users", "", http.StatusForbidden},
		{"POST", "/api/v1/tokens", "", http.StatusForbidden},
		{"GET", "/app/api/auth/me", "", http.StatusUnauthorized},
	} {
		if code, body := a.raw(c.method, c.path, reader, c.project, map[string]any{"name": "x", "permission": "read"}); code != c.want {
			t.Errorf("%s %s with a token: %d %s", c.method, c.path, code, body)
		}
	}

	code, out := a.call("GET", "/api/v1/projects", reader, "", nil)
	if list, _ := out["projects"].([]any); code != http.StatusOK || len(list) != 1 {
		t.Errorf("a token's projects: %d %v", code, out)
	}

	code, out = a.call("GET", "/api/v1/repos", ci, "", nil)
	if list, _ := out["repos"].([]any); code != http.StatusOK || len(list) != 1 {
		t.Errorf("a repository token lists: %d %v", code, out)
	}

	// Expired and revoked tokens stop.
	expired := tokenmodel.TokenPrefix + "expired-" + ids.New()
	past := time.Now().UTC().Add(-time.Minute)
	must(t, st.AccessToken.Create(t.Context(), &tokenmodel.Token{ID: ids.New(), ProjectID: p.ID, Name: "old",
		Permission: tokenmodel.Read, ExpiresAt: &past}, crypto.HashToken(expired), ""))
	if code, _ := a.raw("GET", "/api/v1/repos", expired, "", nil); code != http.StatusUnauthorized {
		t.Errorf("an expired token: %d", code)
	}

	if code, _ := a.raw("DELETE", "/api/v1/tokens/mirror", owner, p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("revoke: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/repos", reader, "", nil); code != http.StatusUnauthorized {
		t.Errorf("a revoked token: %d", code)
	}

	// Past three refused tokens in a minute, the address gets 429 even with a good one.
	for range 3 {
		send(t, srv, "GET", "/r/"+p.Name+"/stable/key.asc", nil, map[string]string{"Authorization": basic(reader)})
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/stable/key.asc", nil, map[string]string{"Authorization": basic(ci)}); code != http.StatusTooManyRequests {
		t.Errorf("after refused tokens: %d", code)
	}
}

// A token holds no more than its maker does now: a maker narrowed, removed from the project or disabled takes the
// tokens they made with them.
func TestAccessTokenFollowsMaker(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}
	ctx := t.Context()

	p := newProject(t, st, "maker")
	owner := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "stable"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	email := "maker-" + ids.New()[28:] + "@example.com"
	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: email, PasswordHash: hash, Role: usermodel.RoleMember}
	must(t, st.User.Put(ctx, u))
	role := &projectmodel.Role{ID: ids.New(), ProjectID: p.ID, Name: "maker", Permissions: []string{
		"repos:read", "packages:read", "packages:write", "packages:delete", "tokens:write"}}
	must(t, st.Project.PutRole(ctx, role))
	must(t, st.Project.PutMember(ctx, &projectmodel.Member{ProjectID: p.ID, UserID: u.ID, RoleID: role.ID}))
	session := sessionToken(t, srv, email, "correct horse battery")

	code, out := a.call("POST", "/api/v1/tokens", session, p.ID, map[string]any{"name": "ci", "permission": "delete"})
	secret, _ := out["secret"].(string)
	if code != http.StatusCreated {
		t.Fatalf("mint: %d %v", code, out)
	}

	reads := func() int {
		code, _ := a.raw("GET", "/api/v1/repos", secret, "", nil)

		return code
	}

	if code := reads(); code != http.StatusOK {
		t.Fatalf("the token works: %d", code)
	}

	// Narrowed below what the token holds.
	role.Permissions = []string{"repos:read", "packages:read", "packages:write", "tokens:write"}
	must(t, st.Project.PutRole(ctx, role))
	if code := reads(); code != http.StatusUnauthorized {
		t.Errorf("the maker narrowed: %d", code)
	}

	role.Permissions = append(role.Permissions, "packages:delete")
	must(t, st.Project.PutRole(ctx, role))
	if code := reads(); code != http.StatusOK {
		t.Errorf("the maker widened again: %d", code)
	}

	// Removed from the project.
	_, err := st.Project.DeleteMember(ctx, p.ID, u.ID)
	must(t, err)
	if code := reads(); code != http.StatusUnauthorized {
		t.Errorf("the maker removed: %d", code)
	}
}

// Past the refused tokens an address may send, every kind of repository answers 429, and so does the registry for a
// name it does not hold.
func TestRefusedTokensEveryType(t *testing.T) {
	_, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.RateLimit.TokenFailuresPerMinute = 2
	srv := server.New(rt)
	a := projectClient{t: t, srv: srv}

	p := newProject(t, st, "refused")
	owner := member(t, st, a, p, permission.All)
	if code, out := a.call("POST", "/api/v1/repos", owner, p.ID, map[string]any{"name": "js", "type": "npm"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	bad := map[string]string{"Authorization": basic(tokenmodel.TokenPrefix + "wrong")}
	for range 2 {
		if code, _ := send(t, srv, "GET", "/v2/"+p.Name+"/nothing/manifests/latest", nil, bad); code != http.StatusUnauthorized {
			t.Errorf("a refused token on an unknown image: %d", code)
		}
	}

	if code, _ := send(t, srv, "GET", "/r/"+p.Name+"/js/leftpad", nil, bad); code != http.StatusTooManyRequests {
		t.Errorf("an npm repository past the limit: %d", code)
	}

	if code, _ := send(t, srv, "GET", "/v2/"+p.Name+"/nothing/manifests/latest", nil, bad); code != http.StatusTooManyRequests {
		t.Errorf("the registry past the limit: %d", code)
	}
}
