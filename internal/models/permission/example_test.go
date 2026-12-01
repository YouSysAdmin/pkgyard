package permission_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/models/permission"
)

func ExampleParse() {
	r, a, ok := permission.Parse("repos:write")
	fmt.Println(r, a, ok)

	_, _, ok = permission.Parse("repos:fly")
	fmt.Println(ok)
	// Output:
	// repos write true
	// false
}

// A role's permissions are a Set, and the wildcard holds every one.
func ExampleSet_Has() {
	s := permission.FromStrings([]string{"repos:read", "packages:write"})
	fmt.Println(s.Has(permission.ResourceRepos, permission.ActionRead))
	fmt.Println(s.Has(permission.ResourceRepos, permission.ActionWrite))

	all := permission.FromStrings([]string{permission.All})
	fmt.Println(all.Has(permission.ResourceRepos, permission.ActionWrite))
	// Output:
	// true
	// false
	// true
}
