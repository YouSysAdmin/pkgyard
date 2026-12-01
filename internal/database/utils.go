package database

import (
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Rebind converts the `?` placeholders stores are written with into Postgres's $1..$N.
// The scan is textual, so literal question marks stay out of store SQL.
func Rebind(query string) string {
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))

			continue
		}

		b.WriteRune(r)
	}

	return b.String()
}

// UniqueViolation reports whether err is Postgres refusing a duplicate key, and if index is not empty,
// on that index. Matched as a prefix.
func UniqueViolation(err error, index string) bool {
	pg, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pg.Code != "23505" {
		return false
	}

	return index == "" || strings.HasPrefix(pg.ConstraintName, index)
}

// InUse reports whether err is Postgres refusing a delete because another row still refers to the one deleted,
// a project with repositories or a role a member holds: a foreign key violation, or the restrict violation a newer
// Postgres answers for ON DELETE RESTRICT.
func InUse(err error) bool {
	pg, ok := errors.AsType[*pgconn.PgError](err)

	return ok && (pg.Code == "23503" || pg.Code == "23001")
}

// MalformedID reports whether err is Postgres refusing a parameter that cannot be a uuid.
// Matched on the routine, not the translated message, and only the uuid routine:
// a malformed integer is a bug that must keep failing loudly.
func MalformedID(err error) bool {
	pg, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return false
	}

	return pg.Code == "22P02" && pg.Routine == "string_to_uuid"
}

// Like turns a hostname word into an ILIKE pattern. A plain word is a substring match. A word with * or ?
// is a glob, anchored at both ends, with the SQL wildcards it contains escaped (the default escape is the backslash).
func Like(word string) string {
	if !strings.ContainsAny(word, "*?") {
		return Contains(word)
	}

	return Glob(word)
}

// Contains is a substring pattern for text a person typed into a search box,
// with every SQL wildcard in it taken literally.
func Contains(text string) string {
	return "%" + likeEscape.Replace(text) + "%"
}

var likeEscape = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// Glob turns a word into a LIKE pattern matched whole: * and ? are the wildcards, a plain word is an exact match.
// Package names and versions are compared this way, where a substring would be a surprise.
func Glob(word string) string {
	var sb strings.Builder
	for _, r := range word {
		switch r {
		case '*':
			sb.WriteByte('%')
		case '?':
			sb.WriteByte('_')
		default:
			sb.WriteString(likeEscape.Replace(string(r)))
		}
	}

	return sb.String()
}

// ProjectClause limits a query to the project a request is about: every row when the project is empty, an
// administrator over every project, otherwise the project's own rows and, with shared set, the rows of no project
// too. The clause reads two placeholders, which ProjectArgs supplies.
func ProjectClause(column string, shared bool) string {
	if shared {
		return "(?::text = '' OR " + column + " IS NULL OR " + column + "::text = ?::text)"
	}

	return "(?::text = '' OR " + column + "::text = ?::text)"
}

// ProjectArgs are the two arguments of ProjectClause, in their order.
func ProjectArgs(project string) []any { return []any{project, project} }

// ProjectName is the select column of the name of the project col names, empty for none, for a list read that
// shows the project without a join.
func ProjectName(col string) string {
	return "COALESCE((SELECT pr.name FROM projects pr WHERE pr.id = " + col + "), '')"
}

// Frozen is the condition of a freeze in force on the table alias: frozen, and no end or an end ahead.
func Frozen(alias string) string {
	return "(" + alias + ".frozen AND (" + alias + ".frozen_until IS NULL OR " + alias + ".frozen_until > now()))"
}

// AnyOf renders one condition per value joined with OR, in parentheses, for a filter word with alternatives: clause
// is the condition of one value and args what it reads for that value.
func AnyOf(clause string, values []string, args func(value string) []any) (string, []any) {
	parts := make([]string, 0, len(values))
	all := make([]any, 0, len(values))
	for _, v := range values {
		parts = append(parts, clause)
		all = append(all, args(v)...)
	}

	return "(" + strings.Join(parts, " OR ") + ")", all
}
