package eventstream

import (
	"log/slog"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/database/dbtest"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	sessmodel "github.com/yousysadmin/pkgyard/internal/models/session"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// An open stream ends once its member leaves the project or its session is revoked.
func TestRecheckDropsLostAccess(t *testing.T) {
	db, st := dbtest.Open(t)
	defer func() { _ = db.Close() }()

	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	h := &Handler{Runtime: &env.Runtime{Log: slog.New(slog.DiscardHandler), Store: st}}
	tail := ids.New()[28:]
	u := &usermodel.User{ID: ids.New(), Email: "stream-" + tail + "@example.com", Role: usermodel.RoleMember}
	must(st.User.Put(ctx, u))
	p := &projectmodel.Project{ID: ids.New(), Name: "stream-" + tail}
	must(st.Project.Put(ctx, p))
	role := &projectmodel.Role{ID: ids.New(), ProjectID: p.ID, Name: "readers", Permissions: []string{"repos:read"}}
	must(st.Project.PutRole(ctx, role))
	must(st.Project.PutMember(ctx, &projectmodel.Member{ProjectID: p.ID, UserID: u.ID, RoleID: role.ID}))
	now := time.Now().UTC()
	sess := &sessmodel.Session{ID: ids.New(), UserID: u.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	must(st.Session.Put(ctx, sess))

	rc := &domain.RequestContext{User: u, SessionID: sess.ID, Project: p, Permissions: permission.FromStrings(role.Permissions)}
	if h.recheck(rc) == nil {
		t.Fatal("a live member lost the stream")
	}

	if _, err := st.Project.DeleteMember(ctx, p.ID, u.ID); err != nil {
		t.Fatal(err)
	}

	if h.recheck(rc) != nil {
		t.Fatal("a removed member kept the stream")
	}

	must(st.Project.PutMember(ctx, &projectmodel.Member{ProjectID: p.ID, UserID: u.ID, RoleID: role.ID}))
	if _, err := st.Session.Revoke(ctx, u.ID, sess.ID); err != nil {
		t.Fatal(err)
	}

	if h.recheck(rc) != nil {
		t.Fatal("a revoked session kept the stream")
	}
}
