package database

// RefClause is the tail of a lookup by id or name over the table alias, whose rows a project owns or share: the one of
// that id, else the one of that name among the project's and the shared ones, the project's before a shared one of the
// same name. Without a project every row is looked at and the shared one of a name comes first, the only one every
// project may use. RefArgs supplies its arguments.
func RefClause(alias string) string {
	return `
		WHERE (` + alias + `.id::text = ? OR ` + alias + `.name = ?)
			AND ` + ProjectClause(alias+".project_id", true) + `
		ORDER BY ` + alias + `.id::text = ? DESC, (` + alias + `.project_id IS NULL) = (?::text <> ''), ` + alias + `.id
		LIMIT 1`
}

// RefArgs are the arguments of RefClause, in its order.
func RefArgs(ref, project string) []any {
	return append(append([]any{ref, ref}, ProjectArgs(project)...), ref, project)
}
