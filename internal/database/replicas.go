package database

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yousysadmin/pkgyard/internal/core/retry"
)

// Reader hands out the handle a read that tolerates lag goes to.
type Reader interface {
	Pick() *sql.DB
}

// Replicas spreads lag tolerant reads over streaming replicas, round robin over the ones that are up and within
// the lag limit, and falls back to the primary when none is. A health loop keeps the set current.
type Replicas struct {
	primary  *sql.DB
	list     []*replica
	next     atomic.Uint64
	maxLag   time.Duration
	interval time.Duration
	log      *slog.Logger

	stop context.CancelFunc
	done sync.WaitGroup
}

type replica struct {
	name string
	db   *sql.DB

	// check reads the state of the server, swapped in tests.
	check func(ctx context.Context) (standby bool, lag time.Duration, err error)

	mu      sync.Mutex
	checked bool
	healthy bool
	lag     time.Duration
	err     string
	warned  bool
}

// ReplicaStatus is one replica as the System page shows it.
type ReplicaStatus struct {
	Name    string `json:"name"`
	Healthy bool   `json:"healthy"`

	// Lag in nanoseconds, see the json/v2 note on durations.
	Lag   int64  `json:"lag"`
	Error string `json:"error,omitempty"`
}

// replicaLag is how far a standby is behind: nothing when it replayed all it received,
// otherwise the age of the last replayed transaction.
const replicaLag = `
SELECT
	pg_is_in_recovery(),
	CASE
		WHEN NOT pg_is_in_recovery() OR pg_last_wal_receive_lsn() = pg_last_wal_replay_lsn() THEN 0
		ELSE COALESCE(EXTRACT(EPOCH FROM now() - pg_last_xact_replay_timestamp()), 0)
	END`

// NamedDB is an opened replica and a name for it that is safe to log.
type NamedDB struct {
	Name string
	DB   *sql.DB
}

// NewReplicas wraps opened replica handles, checks them once and starts the health loop.
// Close stops it and closes the handles.
func NewReplicas(primary *sql.DB, dbs []NamedDB, maxLag, interval time.Duration, log *slog.Logger) *Replicas {
	r := &Replicas{primary: primary, maxLag: maxLag, interval: interval, log: log}
	for _, d := range dbs {
		db := d.DB
		rep := &replica{name: d.Name, db: db}
		rep.check = func(ctx context.Context) (bool, time.Duration, error) {
			var standby bool
			var seconds float64
			err := db.QueryRowContext(ctx, replicaLag).Scan(&standby, &seconds)

			return standby, time.Duration(seconds * float64(time.Second)), err
		}
		r.list = append(r.list, rep)
	}

	r.checkAll(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	r.stop = cancel
	r.done.Go(func() { retry.Every(ctx, interval, func() { r.checkAll(ctx) }) })

	return r
}

func (r *Replicas) checkAll(ctx context.Context) {
	for _, rep := range r.list {
		cctx, cancel := context.WithTimeout(ctx, r.interval)
		standby, lag, err := rep.check(cctx)
		cancel()
		r.record(rep, standby, lag, err)
	}
}

// record takes a replica in or out and logs each change.
func (r *Replicas) record(rep *replica, standby bool, lag time.Duration, err error) {
	rep.mu.Lock()
	defer rep.mu.Unlock()

	was := rep.healthy
	rep.lag, rep.err = lag, ""
	switch {
	case err != nil:
		rep.healthy, rep.err = false, err.Error()
	case lag > r.maxLag:
		rep.healthy, rep.err = false, "behind by "+lag.Round(time.Millisecond).String()
	default:
		rep.healthy = true
	}

	// A primary given as a replica answers correctly, only not off the primary's back.
	if err == nil && !standby && !rep.warned {
		rep.warned = true
		r.log.Warn("database replica is not a standby", "replica", rep.name)
	}

	first := !rep.checked
	rep.checked = true
	if first || rep.healthy != was {
		if rep.healthy {
			r.log.Info("database replica in use", "replica", rep.name, "lag", lag)
		} else {
			r.log.Warn("database replica left out", "replica", rep.name, "reason", rep.err)
		}
	}
}

// Pick returns the next healthy replica, or the primary. Nil on a nil Replicas, which Base reads as the primary.
func (r *Replicas) Pick() *sql.DB {
	if r == nil {
		return nil
	}

	if len(r.list) == 0 {
		return r.primary
	}

	n := len(r.list)
	start := int(r.next.Add(1) % uint64(n))
	for i := range n {
		rep := r.list[(start+i)%n]
		rep.mu.Lock()
		ok := rep.healthy
		rep.mu.Unlock()
		if ok {
			return rep.db
		}
	}

	return r.primary
}

// Status lists the replicas in the order they were configured.
func (r *Replicas) Status() []ReplicaStatus {
	if r == nil {
		return []ReplicaStatus{}
	}

	out := make([]ReplicaStatus, 0, len(r.list))
	for _, rep := range r.list {
		rep.mu.Lock()
		out = append(out, ReplicaStatus{Name: rep.name, Healthy: rep.healthy, Lag: int64(rep.lag), Error: rep.err})
		rep.mu.Unlock()
	}

	return out
}

// Close stops the health loop and closes the replica handles.
func (r *Replicas) Close() error {
	if r == nil {
		return nil
	}

	r.stop()
	r.done.Wait()

	var errs []error
	for _, rep := range r.list {
		errs = append(errs, rep.db.Close())
	}

	return errors.Join(errs...)
}

// unreachable reports an error that says nothing about the query, only that the server
// did not answer it, so the primary may.
func unreachable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}

	if errors.Is(err, sql.ErrNoRows) {
		return false
	}

	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		// Class 57: the server is shutting down or not accepting yet. 40001:
		// a standby cancelled the read in a replication conflict.
		return pgErr.Code[:2] == "57" || pgErr.Code == "40001"
	}

	return true
}
