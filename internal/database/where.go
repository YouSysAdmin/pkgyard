package database

import (
	"strings"
)

// Where collects the conditions of a filter as they are decided, each with its arguments, and renders them once.
type Where struct {
	clauses []string
	args    []any
}

// And adds a condition and its arguments.
func (w *Where) And(clause string, args ...any) {
	w.clauses = append(w.clauses, clause)
	w.args = append(w.args, args...)
}

// AndAny adds a condition that holds for any of the values, see AnyOf.
func (w *Where) AndAny(clause string, values []string, args func(value string) []any) {
	or, all := AnyOf(clause, values, args)
	w.And(or, all...)
}

// Clauses joins the conditions with AND, without the keyword, so they serve a NOT EXISTS as well. Empty for none.
func (w *Where) Clauses() string { return strings.Join(w.clauses, " AND ") }

// String is the WHERE clause with a leading space, or nothing when no condition was added, so it appends to a
// statement as is.
func (w *Where) String() string {
	if len(w.clauses) == 0 {
		return ""
	}

	return " WHERE " + w.Clauses()
}

// Args are the arguments of the conditions, in order.
func (w *Where) Args() []any { return w.args }
