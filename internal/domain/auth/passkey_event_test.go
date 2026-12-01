package auth

import (
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/domain/eventstream"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// A passkey added to one account reaches that account and the administrators, never a member of a project.
func TestPasskeyChangedReachesOwnerAndAdmins(t *testing.T) {
	bus := eventbus.New()
	events, stop := bus.Subscribe(1)
	defer stop()

	h := &Handler{Runtime: &env.Runtime{Events: bus}}
	owner := &usermodel.User{ID: "u-owner", Email: "owner@b.example", Role: usermodel.RoleMember}
	h.passkeyChanged(owner, "yubikey-b", "added")
	e := <-events
	if e.UserID != owner.ID {
		t.Fatalf("event = %+v, want it about %s", e, owner.ID)
	}

	member := &domain.RequestContext{
		User:        &usermodel.User{ID: "u-member", Role: usermodel.RoleMember},
		Project:     &projectmodel.Project{ID: "proj-a"},
		Permissions: permission.FromStrings([]string{permission.All}),
	}
	if eventstream.Receives(member, e) {
		t.Error("a member of another project heard of the passkey")
	}

	if !eventstream.Receives(&domain.RequestContext{User: owner}, e) {
		t.Error("the owner did not hear of the passkey")
	}

	if !eventstream.Receives(&domain.RequestContext{User: &usermodel.User{ID: "u-admin", Role: usermodel.RoleAdmin}}, e) {
		t.Error("an administrator did not hear of the passkey")
	}
}
