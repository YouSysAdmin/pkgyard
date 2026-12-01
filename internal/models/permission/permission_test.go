package permission

import "testing"

func TestCatalogueShape(t *testing.T) {
	seen := map[Resource]bool{}
	for _, d := range Registry {
		if seen[d.Resource] {
			t.Errorf("%s twice", d.Resource)
		}

		seen[d.Resource] = true
		if len(d.Actions) == 0 || d.Label == "" || d.Description == "" {
			t.Errorf("%s is incomplete", d.Resource)
		}
	}
}

func TestSet(t *testing.T) {
	s := FromStrings([]string{"repos:read", "packages:write", "repos:bogus", "nope:read"})
	if !s.Has(ResourceRepos, ActionRead) || s.Has(ResourceRepos, ActionWrite) || !s.Has(ResourcePackages, ActionWrite) || s.Has(ResourceKeys, ActionWrite) {
		t.Fatalf("set = %v", s.List())
	}

	if len(s) != 2 {
		t.Fatalf("unknown permissions kept: %v", s.List())
	}

	if !s.Covers([]string{"repos:read"}) || s.Covers([]string{"keys:write"}) || s.Covers([]string{All}) {
		t.Fatal("covers")
	}

	if all := FromStrings([]string{All}); !all.Has(ResourceTokens, ActionDelete) || !all.Covers([]string{All}) {
		t.Fatal("the wildcard")
	}

	if Valid("packages:fly") || !Valid("packages:write") || !Valid(All) {
		t.Fatal("valid")
	}
}
