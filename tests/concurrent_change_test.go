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

// during runs change in a transaction, sends the request while it is not committed yet and commits once the request
// waits for it: the request has read the row as it was before the change.
func during(t *testing.T, db *sql.DB, change func(tx *sql.Tx) error, request func() (int, map[string]any)) (int, map[string]any) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	must(t, err)
	defer func() { _ = tx.Rollback() }()

	must(t, change(tx))

	var code int
	var out map[string]any
	done := make(chan error, 1)
	go func() {
		defer func() { done <- nil }()

		code, out = request()
	}()

	waitBlocked(t, db, done)
	must(t, tx.Commit())
	must(t, <-done)

	return code, out
}

// Of two administrators taking each other's rights away at the same moment one stays, however the second does it.
func TestLastAdminAtOnce(t *testing.T) {
	db, st := dbtest.Open(t)
	a := projectClient{t: t, srv: server.New(testRuntime(st))}

	for name, tc := range map[string]struct {
		method string
		body   map[string]any
	}{
		"demoted":  {"PATCH", map[string]any{"role": "member"}},
		"disabled": {"PATCH", map[string]any{"disabled": true}},
		"deleted":  {"DELETE", nil},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := db.Exec(`DELETE FROM users`)
			must(t, err)
			first := &usermodel.User{ID: ids.New(), Email: "first@example.com", Role: usermodel.RoleAdmin}
			must(t, st.User.Put(t.Context(), first))
			second := person(t, st, a, usermodel.RoleAdmin, nil)

			// The first administrator demotes the second, who takes the first one's rights at the same moment.
			code, out := during(t, db, func(tx *sql.Tx) error {
				if _, err := tx.Exec(`SELECT 1 FROM users WHERE role = 'admin' ORDER BY id FOR NO KEY UPDATE`); err != nil {
					return err
				}

				_, err := tx.Exec(`UPDATE users SET role = 'member' WHERE id <> $1`, first.ID)

				return err
			}, func() (int, map[string]any) {
				return a.call(tc.method, "/api/v1/users/"+first.ID, second, "", tc.body)
			})
			if code != http.StatusConflict {
				t.Errorf("the last administrator %s: %d %v", name, code, out)
			}

			var admins int
			must(t, db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND NOT disabled`).Scan(&admins))
			if admins != 1 {
				t.Errorf("%d administrators are left", admins)
			}
		})
	}
}

// An edit of one part of an account, a role, a project or a webhook leaves what another request changed meanwhile.
func TestEditKeepsOtherChanges(t *testing.T) {
	db, st := dbtest.Open(t)
	a := projectClient{t: t, srv: server.New(testRuntime(st))}
	admin := person(t, st, a, usermodel.RoleAdmin, nil)
	p := newProject(t, st, "edit")
	tok := member(t, st, a, p, permission.All)
	exec := func(q string, args ...any) func(tx *sql.Tx) error {
		return func(tx *sql.Tx) error {
			_, err := tx.Exec(q, args...)

			return err
		}
	}

	t.Run("account", func(t *testing.T) {
		u := &usermodel.User{ID: ids.New(), Email: "old@example.com", Role: usermodel.RoleMember}
		must(t, st.User.Put(t.Context(), u))
		code, out := during(t, db, exec(`UPDATE users SET disabled = true WHERE id = $1`, u.ID), func() (int, map[string]any) {
			return a.call("PATCH", "/api/v1/users/"+u.ID, admin, "", map[string]any{"email": "new@example.com"})
		})
		got, _ := out["user"].(map[string]any)
		if code != http.StatusOK || got["disabled"] != true || got["email"] != "new@example.com" {
			t.Errorf("a new email of an account disabled meanwhile: %d %v", code, out)
		}
	})

	t.Run("role", func(t *testing.T) {
		r := &projectmodel.Role{ID: ids.New(), ProjectID: p.ID, Name: "Builders",
			Permissions: []string{"repos:read", "repos:write"}}
		must(t, st.Project.PutRole(t.Context(), r))
		path := "/api/v1/project/roles/" + r.ID
		describe := func() (int, map[string]any) {
			return a.call("PATCH", path, tok, p.ID, map[string]any{"description": "build"})
		}

		// The permissions are what the caller is held to, so a role narrowed or widened meanwhile is looked at again.
		code, out := during(t, db, exec(`UPDATE project_roles SET permissions = '["repos:read"]' WHERE id = $1`, r.ID), describe)
		now, err := st.Project.Role(t.Context(), p.ID, r.ID)
		must(t, err)
		if code != http.StatusConflict || len(now.Permissions) != 1 || now.Description != "" {
			t.Errorf("a role narrowed meanwhile: %d %v, now %+v", code, out, now)
		}

		code, out = during(t, db, exec(`UPDATE project_roles SET name = 'Makers' WHERE id = $1`, r.ID), describe)
		got, _ := out["role"].(map[string]any)
		if code != http.StatusOK || got["name"] != "Makers" || got["description"] != "build" {
			t.Errorf("a role renamed meanwhile: %d %v", code, out)
		}

		code, out = during(t, db, exec(`DELETE FROM project_roles WHERE id = $1`, r.ID), describe)
		now, err = st.Project.Role(t.Context(), p.ID, r.ID)
		if code != http.StatusConflict || err != nil || now != nil {
			t.Errorf("a role deleted meanwhile: %d %v, now %+v %v", code, out, now, err)
		}
	})

	t.Run("project", func(t *testing.T) {
		code, out := during(t, db, exec(`UPDATE projects SET name = 'edited' WHERE id = $1`, p.ID), func() (int, map[string]any) {
			return a.call("PATCH", "/api/v1/projects/"+p.ID, admin, "", map[string]any{"description": "packages"})
		})
		got, _ := out["project"].(map[string]any)
		if code != http.StatusOK || got["name"] != "edited" || got["description"] != "packages" {
			t.Errorf("a project renamed meanwhile: %d %v", code, out)
		}
	})

	t.Run("webhook", func(t *testing.T) {
		if code, out := a.call("POST", "/api/v1/repos", tok, p.ID, map[string]any{"name": "kit", "visibility": "private"}); code != http.StatusCreated {
			t.Fatalf("create the repository: %d %v", code, out)
		}

		code, out := a.call("POST", "/api/v1/webhooks", tok, p.ID, map[string]any{"name": "ci", "url": "https://hooks.example.com/in",
			"events": []string{"package.uploaded"}, "repo": "kit"})
		if code != http.StatusCreated {
			t.Fatalf("create the webhook: %d %v", code, out)
		}

		id, _ := out["webhook"].(map[string]any)["id"].(string)
		code, out = during(t, db, exec(`UPDATE webhooks SET active = false WHERE id = $1`, id), func() (int, map[string]any) {
			return a.call("PATCH", "/api/v1/webhooks/"+id, tok, p.ID, map[string]any{"name": "builds"})
		})
		got, _ := out["webhook"].(map[string]any)
		if code != http.StatusOK || got["active"] != false || got["name"] != "builds" || got["repo"] != "kit" {
			t.Errorf("a webhook turned off meanwhile: %d %v", code, out)
		}

		// "" and [] are values too: every repository, every event.
		code, out = a.call("PATCH", "/api/v1/webhooks/"+id, tok, p.ID, map[string]any{"repo": "", "events": []string{}})
		w, err := st.Webhook.Find(t.Context(), p.ID, id)
		if code != http.StatusOK || err != nil || w.RepoID != "" || len(w.Events) != 0 {
			t.Errorf("a webhook of everything: %d %v, now %+v %v", code, out, w, err)
		}
	})
}
