// Package database declares the abstraction the persistence backend implements and the Base every domain store embeds.
package database

import "database/sql"

// Database is the backend handle the runtime holds. An interface with one implementation so core/env does not import
// the postgres package just to name a field.
type Database interface {
	// Close releases backend resources. Idempotent.
	Close() error

	// DB returns the underlying handle so stores can issue queries.
	DB() *sql.DB

	// ReplicaStatus lists the read replicas, empty without any.
	ReplicaStatus() []ReplicaStatus
}
