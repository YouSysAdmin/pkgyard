package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	samodel "github.com/yousysadmin/pkgyard/internal/models/serviceaccount"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// person makes an account, an administrator or an owner of p when p is given, and returns a session for it.
func person(t *testing.T, st *store.Store, a projectClient, role string, owns *projectmodel.Project) string {
	t.Helper()
	hash, _ := auth.HashPassword("correct horse battery")
	u := &usermodel.User{ID: ids.New(), Email: "p-" + ids.New()[28:] + "@example.com", PasswordHash: hash, Role: role}
	must(t, st.User.Put(t.Context(), u))
	if owns != nil {
		must(t, st.Project.PutMember(t.Context(), &projectmodel.Member{ProjectID: owns.ID, UserID: u.ID, Owner: true}))
	}

	return sessionToken(t, a.srv, u.Email, "correct horse battery")
}

// A project's owners and the administrators manage its service accounts. A token works on /api/v1 in its project
// with its role's permissions and nowhere else, and stops at expiry, revocation or the account's deletion.
func TestServiceAccounts(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	a := projectClient{t: t, srv: server.New(testRuntime(st))}
	ctx := t.Context()

	pa, pb := newProject(t, st, "a"), newProject(t, st, "b")
	owner := person(t, st, a, usermodel.RoleMember, pa)
	otherOwner := person(t, st, a, usermodel.RoleMember, pb)
	admin := person(t, st, a, usermodel.RoleAdmin, nil)
	manager := member(t, st, a, pa, "members:read", "members:write", "members:delete")

	ci := &projectmodel.Role{ID: ids.New(), ProjectID: pa.ID, Name: "ci", Permissions: []string{
		"repos:read", "repos:write", "packages:read", "packages:write", "members:read", "members:write",
	}}
	must(t, st.Project.PutRole(ctx, ci))

	base := "/api/v1/projects/" + pa.Name + "/service-accounts"

	// Neither a member managing members nor another project's owner manages them, and to the second the project
	// answers as one that does not exist.
	for _, tc := range []struct {
		who, project string
		want         int
	}{{manager, pa.ID, http.StatusForbidden}, {otherOwner, pb.ID, http.StatusNotFound}} {
		if code, body := a.raw("GET", base, tc.who, tc.project, nil); code != tc.want {
			t.Errorf("list by a non owner: %d %s", code, body)
		}

		if code, body := a.raw("POST", base, tc.who, tc.project, map[string]any{"name": "x", "role": "ci"}); code != tc.want {
			t.Errorf("create by a non owner: %d %s", code, body)
		}
	}

	if code, _ := a.raw("GET", "/api/v1/projects/no-such-project/service-accounts", admin, "", nil); code != http.StatusNotFound {
		t.Errorf("an unknown project: %d", code)
	}

	if code, body := a.raw("POST", base, owner, pa.ID, map[string]any{"name": "x", "role": pb.ID}); code != http.StatusBadRequest {
		t.Errorf("a role that is not the project's: %d %s", code, body)
	}

	code, out := a.call("POST", base, owner, pa.ID, map[string]any{"name": "ci", "description": "pipelines", "role": "ci"})
	if code != http.StatusCreated {
		t.Fatalf("create by the owner: %d %v", code, out)
	}

	sa := out["service_account"].(map[string]any)
	if sa["role"] != "ci" || sa["role_id"] != ci.ID || sa["project_id"] != pa.ID || sa["name"] != "ci" {
		t.Errorf("created = %v", sa)
	}

	if code, _ := a.raw("POST", base, owner, pa.ID, map[string]any{"name": "ci", "role": "ci"}); code != http.StatusConflict {
		t.Errorf("a second account of the same name: %d", code)
	}

	if code, body := a.raw("POST", base, admin, "", map[string]any{"name": "spare", "role": ci.ID}); code != http.StatusCreated {
		t.Errorf("create by an administrator: %d %s", code, body)
	}

	if code, out := a.call("PATCH", base+"/spare", admin, "", map[string]any{"description": "kept"}); code != 200 ||
		out["service_account"].(map[string]any)["description"] != "kept" {
		t.Errorf("change by an administrator: %d %v", code, out)
	}

	// Every token expires, never later than the bound.
	if code, out := a.call("POST", base+"/ci/tokens", owner, pa.ID, map[string]any{"name": "long", "expires_in_days": 366}); code != http.StatusBadRequest || out["fields"] == nil {
		t.Errorf("a token past auth.service_token_max_days: %d %v", code, out)
	}

	code, out = a.call("POST", base+"/ci/tokens", owner, pa.ID, map[string]any{"name": "github"})
	if code != http.StatusCreated {
		t.Fatalf("create a token: %d %v", code, out)
	}

	secret, _ := out["secret"].(string)
	tok := out["token"].(map[string]any)
	expires, _ := time.Parse(time.RFC3339Nano, tok["expires_at"].(string))
	if !strings.HasPrefix(secret, samodel.TokenPrefix) || time.Until(expires) < 89*24*time.Hour || time.Until(expires) > 91*24*time.Hour {
		t.Errorf("token = %v, secret %q", tok, secret)
	}

	// The secret is shown once, a list carries the token without it.
	code, body := a.raw("GET", base, owner, pa.ID, nil)
	if code != 200 || strings.Contains(string(body), secret) || strings.Contains(string(body), crypto.HashToken(secret)) ||
		!strings.Contains(string(body), `"github"`) {
		t.Errorf("list: %d %s", code, body)
	}

	// Its role's permissions, in its project, without naming it.
	if code, body := a.raw("GET", "/api/v1/project/roles", secret, "", nil); code != 200 || !strings.Contains(string(body), ci.ID) {
		t.Errorf("members:read in its project: %d %s", code, body)
	}

	if code, _ := a.raw("GET", "/api/v1/project/roles", secret, pa.Name, nil); code != 200 {
		t.Errorf("its own project named: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/project/roles", secret, pb.ID, nil); code != http.StatusForbidden {
		t.Errorf("another project named: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/users", secret, "", nil); code != http.StatusForbidden {
		t.Errorf("an administrator's route: %d", code)
	}

	// The console's own surface is for people: no who am I, no CLI token.
	for _, p := range []string{"/app/api/auth/me", "/app/api/auth/sessions"} {
		if code, _ := a.raw("GET", p, secret, "", nil); code != http.StatusUnauthorized {
			t.Errorf("GET %s: %d", p, code)
		}
	}

	if code, _ := a.raw("POST", "/app/api/auth/cli-token", secret, "", map[string]any{}); code != http.StatusUnauthorized {
		t.Errorf("a CLI token by a service account: %d", code)
	}

	// No members, roles or service accounts, whatever the role holds.
	for _, w := range []struct{ method, path string }{
		{"PUT", "/api/v1/project/members/" + ids.New()}, {"POST", "/api/v1/project/roles"},
		{"POST", base}, {"GET", base}, {"POST", base + "/ci/tokens"},
	} {
		if code, body := a.raw(w.method, w.path, secret, "", map[string]any{"name": "x", "role": "ci"}); code != http.StatusForbidden {
			t.Errorf("%s %s by a service account: %d %s", w.method, w.path, code, body)
		}
	}

	// What it does is recorded as the service account, in its project.
	if code, body := a.raw("POST", "/api/v1/repos", secret, "", map[string]any{"name": "made-by-ci"}); code != http.StatusCreated {
		t.Fatalf("a write within the role: %d %s", code, body)
	}

	entries, _, err := st.Audit.List(ctx, store.AuditFilter{ProjectID: pa.ID, Action: "made-by-ci"}, 10, 0)
	must(t, err)
	if len(entries) != 1 || entries[0].UserEmail != samodel.Label(pa.Name, "ci") || entries[0].UserID != sa["id"] {
		t.Errorf("audit = %+v", entries)
	}

	// Members and accounts list people only.
	if code, body := a.raw("GET", "/api/v1/project/members", owner, pa.ID, nil); code != 200 || strings.Contains(string(body), sa["id"].(string)) {
		t.Errorf("members carry the service account: %d %s", code, body)
	}

	if code, body := a.raw("GET", "/api/v1/users", admin, "", nil); code != 200 || strings.Contains(string(body), sa["id"].(string)) {
		t.Errorf("accounts carry the service account: %d %s", code, body)
	}

	if code, _ := a.raw("PATCH", "/api/v1/users/"+sa["id"].(string), admin, "", map[string]any{"role": "admin"}); code != http.StatusNotFound {
		t.Errorf("a service account made an administrator: %d", code)
	}

	// Expired.
	expired := samodel.TokenPrefix + "expired-" + ids.New()
	must(t, st.ServiceAccount.PutToken(ctx, &samodel.Token{ID: ids.New(), AccountID: sa["id"].(string), Name: "old",
		TokenHash: crypto.HashToken(expired), ExpiresAt: time.Now().UTC().Add(-time.Minute)}))
	if code, _ := a.raw("GET", "/api/v1/project/roles", expired, "", nil); code != http.StatusUnauthorized {
		t.Errorf("an expired token: %d", code)
	}

	// Revoked.
	if code, _ := a.raw("DELETE", base+"/ci/tokens/"+tok["id"].(string), owner, pa.ID, nil); code != http.StatusNoContent {
		t.Errorf("revoke: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/project/roles", secret, "", nil); code != http.StatusUnauthorized {
		t.Errorf("a revoked token: %d", code)
	}

	if code, _ := a.raw("DELETE", base+"/ci/tokens/"+tok["id"].(string), owner, pa.ID, nil); code != http.StatusNotFound {
		t.Errorf("revoke twice: %d", code)
	}

	// Deleted with its account.
	_, out = a.call("POST", base+"/ci/tokens", owner, pa.ID, map[string]any{"name": "again", "expires_in_days": 365})
	again, _ := out["secret"].(string)
	if code, _ := a.raw("GET", "/api/v1/project/roles", again, "", nil); code != 200 {
		t.Errorf("a new token: %d", code)
	}

	if code, _ := a.raw("DELETE", base+"/ci", owner, pa.ID, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}

	if code, _ := a.raw("GET", "/api/v1/project/roles", again, "", nil); code != http.StatusUnauthorized {
		t.Errorf("a token of a deleted account: %d", code)
	}

	// A project goes with its service accounts.
	empty := &projectmodel.Project{ID: ids.New(), Name: "empty-" + ids.New()[28:]}
	must(t, st.Project.Put(ctx, empty))
	role := &projectmodel.Role{ID: ids.New(), ProjectID: empty.ID, Name: "r", Permissions: []string{}}
	must(t, st.Project.PutRole(ctx, role))
	code, out = a.call("POST", "/api/v1/projects/"+empty.ID+"/service-accounts", admin, "", map[string]any{"name": "bot", "role": "r"})
	if code != http.StatusCreated {
		t.Fatalf("create in an empty project: %d %v", code, out)
	}

	if code, body := a.raw("DELETE", "/api/v1/projects/"+empty.ID, admin, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete the project: %d %s", code, body)
	}

	if u, err := st.User.GetByID(ctx, out["service_account"].(map[string]any)["id"].(string)); err != nil || u != nil {
		t.Errorf("the account of a deleted project: %+v %v", u, err)
	}
}

// newProject stores a project named for tag.
func newProject(t *testing.T, st *store.Store, tag string) *projectmodel.Project {
	t.Helper()
	p := &projectmodel.Project{ID: ids.New(), Name: "proj-" + tag + "-" + ids.New()[28:]}
	must(t, st.Project.Put(t.Context(), p))

	return p
}
