package postgres

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/yousysadmin/pkgyard/internal/database"
)

type downReplica struct{ db *sql.DB }

func (d downReplica) Pick() *sql.DB { return d.db }

func TestReplicaReadsAgainstTheDatabase(t *testing.T) {
	dsn := os.Getenv("PKGYARD_TEST_DSN")
	if dsn == "" {
		t.Skip("PKGYARD_TEST_DSN not set, see task test-db")
	}

	ctx := t.Context()
	pg, err := Open(ctx, dsn, true, Pool{MaxOpen: 4})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = pg.Close() }()

	// A replica that does not answer hands its reads to the primary.
	down, _ := sql.Open("pgx", "postgres://127.0.0.1:1/none?connect_timeout=1")
	defer func() { _ = down.Close() }()

	b := database.NewBase(pg.DB())
	b.SetReader(downReplica{down})
	var one int
	if err := b.ReadQueryRow(ctx, `SELECT ?::int`, 1).Scan(&one); err != nil || one != 1 {
		t.Fatalf("row read through a down replica: %d %v", one, err)
	}

	rows, err := b.ReadQuery(ctx, `SELECT ?::int`, 2)
	if err != nil {
		t.Fatalf("read through a down replica: %v", err)
	}

	defer func() { _ = rows.Close() }()

	if !rows.Next() || rows.Err() != nil {
		t.Fatalf("read through a down replica returned no row: %v", rows.Err())
	}

	// The database itself as a replica: checked, healthy, and used.
	if err := pg.OpenReplicas([]string{dsn, "postgres://127.0.0.1:1/none?connect_timeout=1"}, Pool{MaxOpen: 2}, 5*time.Second, time.Hour); err != nil {
		t.Fatal(err)
	}

	st := pg.ReplicaStatus()
	if len(st) != 2 || !st[0].Healthy || st[1].Healthy || st[1].Error == "" {
		t.Fatalf("status: %+v", st)
	}

	s := BindStore(pg)
	if _, err := s.Project.List(ctx, ""); err != nil {
		t.Fatalf("a list on a replica: %v", err)
	}
}

// Against a real streaming replica (task test-replica): lag tolerant reads land on the standby,
// everything else on the primary, and a write shows up on the standby within the lag limit.
func TestStreamingReplica(t *testing.T) {
	dsn, replicaDSN := os.Getenv("PKGYARD_TEST_DSN"), os.Getenv("PKGYARD_TEST_REPLICA_DSN")
	if dsn == "" || replicaDSN == "" {
		t.Skip("PKGYARD_TEST_REPLICA_DSN not set, see task test-replica")
	}

	ctx := t.Context()
	pg, err := Open(ctx, dsn, true, Pool{MaxOpen: 4})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = pg.Close() }()

	if err := pg.OpenReplicas([]string{replicaDSN}, Pool{MaxOpen: 2}, 10*time.Second, time.Second); err != nil {
		t.Fatal(err)
	}

	if st := pg.ReplicaStatus(); len(st) != 1 || !st[0].Healthy {
		t.Fatalf("the standby is not in use: %+v", pg.ReplicaStatus())
	}

	b := database.NewBase(pg.DB())
	b.SetReader(pg.replicas)
	var standby bool
	if err := b.ReadQueryRow(ctx, `SELECT pg_is_in_recovery()`).Scan(&standby); err != nil || !standby {
		t.Errorf("a lag tolerant read went to the primary: %v %v", standby, err)
	}

	if err := b.QueryRow(ctx, `SELECT pg_is_in_recovery()`).Scan(&standby); err != nil || standby {
		t.Errorf("a plain read went to the standby: %v %v", standby, err)
	}

	// A write on the primary reaches the standby.
	if _, err := b.Exec(ctx, `CREATE TABLE IF NOT EXISTS replica_probe (v text)`); err != nil {
		t.Fatal(err)
	}

	defer func() { _, _ = b.Exec(ctx, `DROP TABLE replica_probe`) }()

	marker := time.Now().Format(time.RFC3339Nano)
	if _, err := b.Exec(ctx, `INSERT INTO replica_probe VALUES (?)`, marker); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		err := b.ReadQueryRow(ctx, `SELECT COUNT(*) FROM replica_probe WHERE v = ?`, marker).Scan(&n)
		if err == nil && n == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("the write never reached the standby: %d %v", n, err)
		}

		time.Sleep(100 * time.Millisecond)
	}
}
