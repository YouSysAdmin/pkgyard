package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// Scanner is what a row and a result set share, the argument of every scan function in the stores.
type Scanner interface {
	Scan(dest ...any) error
}

// Collect reads every row of a result set with scan and closes it on every path. The slice is never nil,
// so an empty result serves as [].
func Collect[T any](rows *sql.Rows, scan func(Scanner) (T, error)) ([]T, error) {
	defer func() { _ = rows.Close() }()

	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}

		out = append(out, v)
	}

	return out, rows.Err()
}

// One scans a single row and answers a missing one as (nil, nil), the contract of every store Get.
func One[T any](row *sql.Row, scan func(Scanner) (*T, error)) (*T, error) {
	v, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	return v, err
}

// Value reads a one column row, the zero value when there is none.
func Value[T any](row *sql.Row) (T, error) {
	var v T
	err := row.Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}

	return v, err
}

// Scan is a scan function over one column for Collect: a list of ids or names.
func Scan[T any](r Scanner) (T, error) {
	var v T
	err := r.Scan(&v)

	return v, err
}

// Affected is the rows a statement changed, for a store method that returns the count or whether one row changed:
// n, err := Affected(s.Exec(...)). An error of the statement or of the count is returned, the count is 0 then.
func Affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}

// Querier runs reads: a Base, or its replica side from Base.Reader.
type Querier interface {
	Query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
}

// List runs one read on q and collects every row with scan: the whole of a store's list method. The query is written
// with `?` placeholders like any other, q rewrites them.
func List[T any](ctx context.Context, q Querier, scan func(Scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return Collect(rows, scan)
}

// Page is a list and its total of one filter: count is the COUNT(*) statement, list the page's, which gets limit and
// offset after args. Both run on q, so a page and its total come from the same side.
func Page[T any](ctx context.Context, q Querier, count, list string, args []any, limit, offset int, scan func(Scanner) (T, error)) ([]T, int, error) {
	var total int
	if err := q.QueryRow(ctx, count, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := q.Query(ctx, list, slices.Concat(args, []any{limit, offset})...)
	if err != nil {
		return nil, 0, err
	}

	out, err := Collect(rows, scan)

	return out, total, err
}
