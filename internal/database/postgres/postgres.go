// Package postgres is the database backend: the pgx driver through database/sql, with a goose-driven schema
// from the repository's migrations directory.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // the pgx driver registers itself as "pgx"
	"github.com/pressly/goose/v3"

	"github.com/yousysadmin/pkgyard/internal/core/text"
	"github.com/yousysadmin/pkgyard/internal/database"
	"github.com/yousysadmin/pkgyard/migrations"
)

// Postgres implements database.Database over a pgx connection pool.
type Postgres struct {
	db       *sql.DB
	replicas *database.Replicas
}

// Pool bounds the connection pool. A zero field keeps the driver default.
type Pool struct {
	MaxOpen     int
	MaxIdle     int
	MaxLifetime time.Duration
}

func (p Pool) apply(db *sql.DB) {
	if p.MaxOpen > 0 {
		db.SetMaxOpenConns(p.MaxOpen)
	}

	if p.MaxIdle > 0 {
		db.SetMaxIdleConns(p.MaxIdle)
	}

	if p.MaxLifetime > 0 {
		db.SetConnMaxLifetime(p.MaxLifetime)
	}
}

// Open connects, verifies the connection and, when migrate is set, applies pending migrations.
// Exactly one server migrates: two processes starting together against an empty database race each other.
// A server that does not migrate refuses to start on a database with no schema at all, with a message that names the fix.
func Open(ctx context.Context, dsn string, migrate bool, pool Pool) (*Postgres, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}

	pool.apply(db)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()

		return nil, fmt.Errorf("ping postgres %s: %w", text.RedactDSN(dsn), err)
	}

	if migrate {
		if err := Migrate(ctx, db); err != nil {
			_ = db.Close()

			return nil, err
		}
	} else {
		var ok bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass('goose_db_version') IS NOT NULL`).Scan(&ok); err != nil {
			_ = db.Close()

			return nil, fmt.Errorf("checking the schema: %w", err)
		}

		if !ok {
			_ = db.Close()

			return nil, fmt.Errorf("the database has no schema and this server was not asked to create one, start exactly one server with --init")
		}
	}

	slog.Info("postgres open", "dsn", text.RedactDSN(dsn), "migrated", migrate)

	return &Postgres{db: db}, nil
}

// migrateLock is the advisory lock the migration runs under, so several servers (or test packages) starting on
// one empty database do not create the same table at once.
const migrateLock = 7_158_662_201

// Migrate applies pending goose migrations from the embedded directory, one process at a time.
func Migrate(ctx context.Context, db *sql.DB) error {
	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("goose set dialect: %w", err)
	}

	// The lock is held by one connection for the whole run, and released on the same one.
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLock); err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}

	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLock)
	}()

	if err := goose.UpContext(ctx, db, "."); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}

	return nil
}

// OpenReplicas connects the read replicas and starts watching them. A replica that cannot be reached now is kept
// and left out until it answers, so a standby down at boot does not stop the server.
func (p *Postgres) OpenReplicas(dsns []string, pool Pool, maxLag, interval time.Duration) error {
	named := make([]database.NamedDB, 0, len(dsns))
	for _, dsn := range dsns {
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			for _, n := range named {
				_ = n.DB.Close()
			}

			return fmt.Errorf("open replica %s: %w", text.RedactDSN(dsn), err)
		}

		pool.apply(db)
		named = append(named, database.NamedDB{Name: text.RedactDSN(dsn), DB: db})
	}

	p.replicas = database.NewReplicas(p.db, named, maxLag, interval, slog.Default().With("component", "replicas"))

	return nil
}

// Close releases the pools. Safe to call more than once.
func (p *Postgres) Close() error {
	return errors.Join(p.replicas.Close(), p.db.Close())
}

// ReplicaStatus lists the read replicas.
func (p *Postgres) ReplicaStatus() []database.ReplicaStatus { return p.replicas.Status() }

// DB is the handle.
func (p *Postgres) DB() *sql.DB { return p.db }
