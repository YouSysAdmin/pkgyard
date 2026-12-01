// Package migrations embeds the schema as an FS the database backend hands to goose. It lives at the repository root,
// beside the SQL, because go:embed cannot reach outside its own package directory.
//
// One file per table, named for the table. An applied file is FROZEN: goose never looks at a version it has run,
// so a change to an existing table is a new file at the next number.
package migrations

import "embed"

// FS is the migrations filesystem.
//
//go:embed *.sql
var FS embed.FS
