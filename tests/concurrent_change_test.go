package tests

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/core/pgp"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain/project"
	"github.com/yousysadmin/pkgyard/internal/domain/user"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
	"github.com/yousysadmin/pkgyard/internal/server"
)

// Of two owners leaving a project at the same moment one stays, however each leaves: demoted, removed or deleted.
func TestLastOwnerAtOnce(t *testing.T) {
	db, st := dbtest.Open(t)
	owner := func(p *projectmodel.Project) string {
		u := &usermodel.User{ID: ids.New(), Email: "o-" + ids.New()[28:] + "@example.com", Role: usermodel.RoleMember}
		must(t, st.User.Put(t.Context(), u))
		must(t, st.Project.PutMember(t.Context(), &projectmodel.Member{ProjectID: p.ID, UserID: u.ID, Owner: true}))

		return u.ID
	}

	for name, tc := range map[string]struct {
		leave func(ctx context.Context, p *projectmodel.Project, userID, roleID string) error
		want  error
	}{
		"demoted": {func(ctx context.Context, p *projectmodel.Project, userID, roleID string) error {
			return st.Project.PutMember(ctx, &projectmodel.Member{ProjectID: p.ID, UserID: userID, RoleID: roleID})
		}, project.ErrLastOwner},
		"removed": {func(ctx context.Context, p *projectmodel.Project, userID, _ string) error {
			_, err := st.Project.DeleteMember(ctx, p.ID, userID)

			return err
		}, project.ErrLastOwner},
		"deleted": {func(ctx context.Context, _ *projectmodel.Project, userID, _ string) error {
			return st.User.Delete(ctx, userID)
		}, user.ErrSoleOwner},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProject(t, st, "owners")
			role := &projectmodel.Role{ID: ids.New(), ProjectID: p.ID, Name: "Readers", Permissions: []string{"repos:read"}}
			must(t, st.Project.PutRole(t.Context(), role))
			first, second := owner(p), owner(p)

			// The first owner is on the way out, as far as a change of owners goes before it commits.
			tx, err := db.BeginTx(t.Context(), nil)
			must(t, err)
			defer func() { _ = tx.Rollback() }()

			_, err = tx.Exec(`SELECT 1 FROM projects WHERE id = $1 FOR NO KEY UPDATE`, p.ID)
			must(t, err)
			_, err = tx.Exec(`UPDATE project_members SET owner = false, role_id = $1 WHERE project_id = $2 AND user_id = $3`,
				role.ID, p.ID, first)
			must(t, err)

			done := make(chan error, 1)
			go func() { done <- tc.leave(t.Context(), p, second, role.ID) }()

			waitBlocked(t, db, done)
			must(t, tx.Commit())
			select {
			case err := <-done:
				if !errors.Is(err, tc.want) {
					t.Errorf("the second owner left with %v, want %v", err, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the second owner still waits")
			}

			var owners int
			must(t, db.QueryRow(`SELECT COUNT(*) FROM project_members WHERE project_id = $1 AND owner`, p.ID).Scan(&owners))
			if owners != 1 {
				t.Errorf("the project has %d owners", owners)
			}
		})
	}
}

// waitBlocked returns once a query of the database waits for a lock, or what done is of has ended without one.
func waitBlocked(t *testing.T, db *sql.DB, done chan error) {
	t.Helper()
	for range 500 {
		var n int
		must(t, db.QueryRow(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event <> 'advisory'`).Scan(&n))
		if n > 0 || len(done) > 0 {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("nothing waits for the lock")
}

// A role is changed, its name included, only by one who holds all it grants: a wide role renamed to what a narrow
// one was called would be handed out in its place.
func TestWiderRoleIsNotRenamed(t *testing.T) {
	_, st := dbtest.Open(t)
	a := projectClient{t: t, srv: server.New(testRuntime(st))}
	p := newProject(t, st, "rename")
	full, narrow := member(t, st, a, p, permission.All), member(t, st, a, p, "members:read", "members:write")
	role := func(name string, perms ...string) string {
		t.Helper()
		code, out := a.call("POST", "/api/v1/project/roles", full, p.ID, map[string]any{"name": name, "permissions": perms})
		if code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, code, out)
		}

		return out["role"].(map[string]any)["id"].(string)
	}

	wide, own := role("Wide", permission.All), role("Greeters", "members:read")
	for _, body := range []map[string]any{{"name": "Readers"}, {"description": "reads"}, {"permissions": []string{"members:read"}}} {
		if code, out := a.call("PATCH", "/api/v1/project/roles/"+wide, narrow, p.ID, body); code != http.StatusForbidden {
			t.Errorf("%v on a wider role: %d %v", body, code, out)
		}
	}

	if code, out := a.call("PATCH", "/api/v1/project/roles/"+own, narrow, p.ID, map[string]any{"name": "Hosts"}); code != http.StatusOK {
		t.Errorf("a role the caller covers renamed: %d %v", code, out)
	}

	if code, out := a.call("PATCH", "/api/v1/project/roles/"+wide, full, p.ID, map[string]any{"name": "Everything"}); code != http.StatusOK {
		t.Errorf("the wide role renamed by one who covers it: %d %v", code, out)
	}
}

// An update of a repository writes what it names: one that was slow, fetching the upstream's key, does not make a
// repository public again that was made private while it ran.
func TestRepoUpdateKeepsOtherChanges(t *testing.T) {
	db, st := dbtest.Open(t)
	rt := testRuntime(st)
	rt.Config.Mirror.UpstreamTimeout, rt.Config.Mirror.AllowPrivate = 5*time.Second, true
	a := projectClient{t: t, srv: server.New(rt)}
	p := newProject(t, st, "update")
	tok := member(t, st, a, p, permission.All)

	key, err := pgp.Generate("upstream", "up@example.com", pgp.Ed25519)
	must(t, err)
	public, err := key.PublicArmored()
	must(t, err)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := db.Exec(`UPDATE repos SET visibility = 'private', browse = true WHERE name = 'kit'`)
		if err != nil {
			t.Error(err)
		}

		_, _ = w.Write([]byte(public))
	}))
	defer upstream.Close()

	if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "kit", "visibility": "public",
		"upstream": upstream.URL, "upstream_format": "apt"}); code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, out)
	}

	code, out := a.call("PATCH", "/api/v1/repos/kit", tok, p.ID, map[string]any{"description": "the kit",
		"upstream_key_url": upstream.URL + "/key.asc", "resign": true})
	got, _ := out["repo"].(map[string]any)
	if code != http.StatusOK || got["visibility"] != "private" || got["browse"] != true || got["description"] != "the kit" {
		t.Errorf("the update answers %d %v", code, out)
	}

	// The key made for signing again is the update's own change.
	r, err := st.Repo.Find(t.Context(), p.ID, "kit")
	if err != nil || r.Public() || !r.Browse || r.Description != "the kit" || r.SigningKeyID == "" {
		t.Errorf("the repository after: %+v %v", r, err)
	}
}
