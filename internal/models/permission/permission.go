// Package permission is the closed catalogue of what a project role can grant: a resource and an action, read,
// write or delete. A project writes its own roles out of it, there are no built-in ones.
package permission

import (
	"slices"
	"strings"
)

// Action is what is done to a resource.
type Action string

// The three actions. Delete is its own: "may change but not remove" is a role people ask for.
const (
	ActionRead   Action = "read"
	ActionWrite  Action = "write"
	ActionDelete Action = "delete"
)

// Resource is a kind of thing in a project.
type Resource string

// The catalogue's resources.
const (
	ResourceRepos    Resource = "repos"
	ResourcePackages Resource = "packages"
	ResourceKeys     Resource = "keys"
	ResourceTokens   Resource = "tokens"
	ResourceMembers  Resource = "members"
	ResourceWebhooks Resource = "webhooks"
)

// All is the wildcard a project owner holds, and a role may hold.
const All = "*"

// Permission is "resource:action", or All.
type Permission string

// Of names a permission.
func Of(r Resource, a Action) Permission { return Permission(string(r) + ":" + string(a)) }

// Definition is one resource as the console's grid shows it, with the actions it has.
// Parse refuses an action a resource does not have.
type Definition struct {
	Resource    Resource `json:"resource"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Actions     []Action `json:"actions"`
}

var actRWD = []Action{ActionRead, ActionWrite, ActionDelete}

// Registry is the catalogue, in the order the grid shows it.
var Registry = []Definition{
	{ResourceRepos, "Repositories", "Repositories, their distributions, components and settings. Write creates and changes them and rebuilds their indexes. Delete removes a repository with its packages.", actRWD},
	{ResourcePackages, "Packages", "Packages in the project's repositories. Write uploads, copies and promotes them. Delete removes them.", actRWD},
	{ResourceKeys, "Signing keys", "The keys repository indexes are signed with. Write generates, imports and rotates them. The private half is never shown.", actRWD},
	{ResourceTokens, "Access tokens", "Tokens that read private repositories or upload packages from CI. Write creates them, delete revokes them.", actRWD},
	{ResourceWebhooks, "Webhooks", "Endpoints the project's events are posted to: uploads, deletes and publishes. Write creates and changes them and sends a delivery again. Delete removes them.", actRWD},
	{ResourceMembers, "Members", "Who belongs to the project and its roles. A holder grants only permissions they hold themselves.", actRWD},
}

// Lookup finds a resource's definition.
func Lookup(r Resource) (Definition, bool) {
	for _, d := range Registry {
		if d.Resource == r {
			return d, true
		}
	}

	return Definition{}, false
}

// Allows reports whether the resource has the action.
func (d Definition) Allows(a Action) bool { return slices.Contains(d.Actions, a) }

// Parse reads "resource:action", refusing a resource or action the catalogue does not have.
func Parse(p string) (Resource, Action, bool) {
	res, act, found := strings.Cut(p, ":")
	if !found {
		return "", "", false
	}

	r, a := Resource(res), Action(act)
	d, ok := Lookup(r)
	if !ok || !d.Allows(a) {
		return "", "", false
	}

	return r, a, true
}

// Valid reports whether p is All or a permission of the catalogue.
func Valid(p string) bool {
	if p == All {
		return true
	}

	_, _, ok := Parse(p)

	return ok
}

// Set is what a caller holds in one project.
type Set map[Permission]struct{}

// NewSet builds a set.
func NewSet(perms ...Permission) Set {
	s := make(Set, len(perms))
	for _, p := range perms {
		s[p] = struct{}{}
	}

	return s
}

// FromStrings reads a stored list, dropping what the catalogue no longer has. All stays All.
func FromStrings(perms []string) Set {
	if slices.Contains(perms, All) {
		return NewSet(All)
	}

	s := make(Set, len(perms))
	for _, p := range perms {
		if r, a, ok := Parse(p); ok {
			s[Of(r, a)] = struct{}{}
		}
	}

	return s
}

// Has reports one permission.
func (s Set) Has(r Resource, a Action) bool {
	if _, ok := s[All]; ok {
		return true
	}

	_, ok := s[Of(r, a)]

	return ok
}

// Covers reports whether every permission in want is held, the check a member makes before handing out a role.
func (s Set) Covers(want []string) bool {
	if _, ok := s[All]; ok {
		return true
	}

	for _, p := range want {
		if p == All {
			return false
		}

		r, a, ok := Parse(p)
		if ok && !s.Has(r, a) {
			return false
		}
	}

	return true
}

// List is the set, sorted, for the wire.
func (s Set) List() []string {
	out := make([]string, 0, len(s))
	for p := range s {
		out = append(out, string(p))
	}

	slices.Sort(out)

	return out
}
