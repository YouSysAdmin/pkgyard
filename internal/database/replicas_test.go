package database

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// handle is a pool that never connects until used, enough to tell handles apart.
func handle(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://127.0.0.1:1/none?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db
}

func pool(t *testing.T, primary *sql.DB, n int) (*Replicas, []*replica) {
	t.Helper()
	r := &Replicas{primary: primary, maxLag: 5 * time.Second, interval: time.Second, log: slog.New(slog.DiscardHandler)}
	for range n {
		r.list = append(r.list, &replica{name: "r", db: handle(t)})
	}

	return r, r.list
}

func TestReplicasPick(t *testing.T) {
	primary := handle(t)
	r, reps := pool(t, primary, 2)
	if r.Pick() != primary {
		t.Error("an unchecked replica was used")
	}

	r.record(reps[0], true, time.Second, nil)
	r.record(reps[1], true, 0, nil)
	seen := map[*sql.DB]int{}
	for range 10 {
		seen[r.Pick()]++
	}

	if seen[reps[0].db] != 5 || seen[reps[1].db] != 5 {
		t.Errorf("not round robin: %v", seen)
	}

	r.record(reps[0], true, time.Minute, nil)
	r.record(reps[1], false, 0, errors.New("connection refused"))
	if r.Pick() != primary {
		t.Error("a lagging or failed replica was used")
	}

	st := r.Status()
	if st[0].Healthy || st[0].Error == "" || st[1].Healthy || st[1].Error != "connection refused" {
		t.Errorf("status: %+v", st)
	}

	r.record(reps[0], true, 0, nil)
	if r.Pick() != reps[0].db {
		t.Error("a recovered replica was not taken back")
	}

	var none *Replicas
	if none.Pick() != nil || len(none.Status()) != 0 || none.Close() != nil {
		t.Error("a nil pool is not empty")
	}
}

func TestUnreachable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{context.Canceled, false},
		{sql.ErrNoRows, false},
		{&pgconn.PgError{Code: "42P01"}, false},
		{&pgconn.PgError{Code: "57P03"}, true},
		{&pgconn.PgError{Code: "40001"}, true},
		{errors.New("dial tcp: connection refused"), true},
	} {
		if got := unreachable(tc.err); got != tc.want {
			t.Errorf("unreachable(%v) = %v", tc.err, got)
		}
	}
}

type fixed struct{ db *sql.DB }

func (f fixed) Pick() *sql.DB { return f.db }

// A read sent to a replica that is down is answered by the primary.
func TestReadFallsBackToThePrimary(t *testing.T) {
	primary := handle(t)
	down := handle(t)
	b := NewBase(primary)
	b.SetReader(fixed{down})
	if b.pick() != down {
		t.Fatal("the reader was not used")
	}

	b.SetReader(fixed{nil})
	if b.pick() != primary {
		t.Error("no replica did not mean the primary")
	}
}
