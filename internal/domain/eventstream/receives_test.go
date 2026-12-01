package eventstream

import (
	"testing"

	"github.com/yousysadmin/pkgyard/internal/core/eventbus"
	"github.com/yousysadmin/pkgyard/internal/domain"
	"github.com/yousysadmin/pkgyard/internal/models/permission"
	projectmodel "github.com/yousysadmin/pkgyard/internal/models/project"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// An event of no project, or about one account, never reaches a member of a project who is not that account.
func TestReceivesKeepsUnscopedEventsFromMembers(t *testing.T) {
	member := &domain.RequestContext{
		User:        &usermodel.User{ID: "u-a", Role: usermodel.RoleMember},
		Project:     &projectmodel.Project{ID: "proj-a"},
		Permissions: permission.FromStrings([]string{"repos:read", "packages:read"}),
	}
	admin := &domain.RequestContext{User: &usermodel.User{ID: "u-admin", Role: usermodel.RoleAdmin},
		Permissions: permission.FromStrings([]string{permission.All})}

	cases := []struct {
		name          string
		e             eventbus.Event
		member, admin bool
	}{
		{"own project", eventbus.Event{Type: "repo.published", RepoID: "r", ProjectID: "proj-a"}, true, true},
		{"other project", eventbus.Event{Type: "repo.published", RepoID: "r", ProjectID: "proj-b"}, false, true},
		{"no project", eventbus.Event{Type: "something.global"}, false, true},
		{"another account", eventbus.Event{Type: "passkey.changed", UserID: "u-b"}, false, true},
		{"the member's account", eventbus.Event{Type: "passkey.changed", UserID: "u-a"}, true, true},
	}
	for _, c := range cases {
		if got := Receives(member, c.e); got != c.member {
			t.Errorf("%s: member receives %v, want %v", c.name, got, c.member)
		}

		if got := Receives(admin, c.e); got != c.admin {
			t.Errorf("%s: admin receives %v, want %v", c.name, got, c.admin)
		}
	}
}
