package database

import (
	"context"
	"database/sql"
)

// Base is the scaffolding every domain store repeats: the handle and the helpers that
// rewrite `?` placeholders. Embed it:
//
//	type Store struct{ database.Base }
//
//	func NewStore(db *sql.DB) *Store { return &Store{database.NewBase(db)} }
//
// One copy, so no store can forget Rebind and send `?` at a driver that wants $1.
type Base struct {
	db     *sql.DB
	reader Reader
}

// NewBase builds the scaffolding around a handle. Every read goes to it, replicas included.
func NewBase(db *sql.DB) Base { return Base{db: db} }

// SetReader sends the ReadQuery reads to r, see Replicas.
func (b *Base) SetReader(r Reader) { b.reader = r }

// DB is the raw handle, reserved for transactions.
func (b *Base) DB() *sql.DB { return b.db }

// Q rewrites the `?` placeholders into $1..$N.
func (b *Base) Q(query string) string { return Rebind(query) }

// Exec runs a statement.
func (b *Base) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return b.db.ExecContext(ctx, b.Q(query), args...)
}

// Query runs a read.
func (b *Base) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return b.db.QueryContext(ctx, b.Q(query), args...)
}

// QueryRow runs a single-row read.
func (b *Base) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return b.db.QueryRowContext(ctx, b.Q(query), args...)
}

// pick is the handle a lag tolerant read goes to.
func (b *Base) pick() *sql.DB {
	if b.reader == nil {
		return b.db
	}

	if db := b.reader.Pick(); db != nil {
		return db
	}

	return b.db
}

// ReadQuery runs a read that tolerates replication lag on a replica: a list or a report, never a read a write of this
// request depends on. A replica that does not answer hands the read to the primary.
func (b *Base) ReadQuery(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	db := b.pick()
	rows, err := db.QueryContext(ctx, b.Q(query), args...)
	if db != b.db && unreachable(err) {
		return b.db.QueryContext(ctx, b.Q(query), args...)
	}

	return rows, err
}

// ReadQueryRow is ReadQuery for one row.
func (b *Base) ReadQueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	db := b.pick()
	row := db.QueryRowContext(ctx, b.Q(query), args...)
	if db != b.db && unreachable(row.Err()) {
		return b.db.QueryRowContext(ctx, b.Q(query), args...)
	}

	return row
}

// Reader is the side reads go to: the replica when asked, else the primary.
func (b *Base) Reader(replica bool) Querier {
	if replica {
		return reader{b}
	}

	return b
}

// reader is a Base's replica side as a Querier.
type reader struct{ b *Base }

func (r reader) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return r.b.ReadQuery(ctx, query, args...)
}

func (r reader) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return r.b.ReadQueryRow(ctx, query, args...)
}

// Tx is one transaction, written to as a Base is: `?` placeholders, and a Querier, so List, Page and One read
// through it.
type Tx struct{ tx *sql.Tx }

// Exec runs a statement in the transaction.
func (t *Tx) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, Rebind(query), args...)
}

// Query runs a read in the transaction.
func (t *Tx) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, Rebind(query), args...)
}

// QueryRow runs a single-row read in the transaction.
func (t *Tx) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, Rebind(query), args...)
}

// InTx runs fn in one transaction on the primary, committed when it returns nil and rolled back otherwise.
func (b *Base) InTx(ctx context.Context, fn func(tx *Tx) error) error {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback() }()

	if err := fn(&Tx{tx: tx}); err != nil {
		return err
	}

	return tx.Commit()
}
