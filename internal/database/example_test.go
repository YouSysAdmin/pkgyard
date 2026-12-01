package database_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/database"
)

// A plain word matches a substring, a word with * or ? is a glob anchored at both ends.
func ExampleLike() {
	fmt.Println(database.Like("web"))
	fmt.Println(database.Like("web-*"))
	fmt.Println(database.Like("db_?"))
	// Output:
	// %web%
	// web-%
	// db\__
}

// Where joins the conditions of a filter with AND and keeps their arguments in order.
func ExampleWhere() {
	var w database.Where
	w.And("status = ?", "online")
	w.And("hostname ILIKE ?", database.Like("web"))

	fmt.Println(w.String())
	fmt.Println(w.Args())
	// Output:
	// WHERE status = ? AND hostname ILIKE ?
	// [online %web%]
}

// Rebind turns the ? placeholders store SQL is written with into the backend's own.
func ExampleRebind() {
	fmt.Println(database.Rebind("SELECT id FROM nodes WHERE project_id = ? AND hostname = ?"))
	// Output: SELECT id FROM nodes WHERE project_id = $1 AND hostname = $2
}
