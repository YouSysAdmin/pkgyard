// Package dbtest opens the test database for store tests. Without PKGYARD_TEST_DSN the tests skip, and say so,
// since a store test that cannot reach Postgres has nothing to assert.
package dbtest

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/yousysadmin/pkgyard/internal/database/postgres"
	"github.com/yousysadmin/pkgyard/internal/domain/store"
)

// testLockKey is the advisory lock a test holds on the test database while it runs.
const testLockKey = 7101_2026

// Open migrates the test database, wipes every table and returns the store. The schema is the real one from migrations.
func Open(t *testing.T) (*sql.DB, *store.Store) {
	t.Helper()
	dsn := os.Getenv("PKGYARD_TEST_DSN")
	if dsn == "" {
		t.Skip("PKGYARD_TEST_DSN not set, see task test-db")
	}

	pg, err := postgres.Open(context.Background(), dsn, true, postgres.Pool{MaxOpen: 4})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = pg.Close() })

	// One database serves every package, and go test runs packages side by side: a test holds the database for its
	// lifetime through an advisory lock on a connection of its own, so another package's wipe waits for it to end.
	lock, err := pg.DB().Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := lock.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", testLockKey); err != nil {
		t.Fatalf("locking the test database: %v", err)
	}

	t.Cleanup(func() {
		_, _ = lock.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", testLockKey)
		_ = lock.Close()
	})

	// Every table the migrations made, read from the catalog so a new one is never left out.
	var tables string
	err = pg.DB().QueryRowContext(context.Background(), `
		SELECT COALESCE(string_agg(quote_ident(tablename), ', '), '')
		FROM pg_tables
		WHERE schemaname = current_schema() AND tablename <> 'goose_db_version'`).Scan(&tables)
	if err != nil {
		t.Fatalf("listing the tables: %v", err)
	}

	if tables != "" {
		if _, err := pg.DB().ExecContext(context.Background(), "TRUNCATE "+tables+" CASCADE"); err != nil {
			t.Fatalf("truncate: %v", err)
		}
	}

	return pg.DB(), postgres.BindStore(pg)
}
