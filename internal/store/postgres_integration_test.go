package store

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

// skipUnlessIntegration skips unless SKYGRID_INTEGRATION=1.
func skipUnlessIntegration(t *testing.T) { t.Helper(); testdb.SkipUnlessIntegration(t) }

func newPostgres(t *testing.T) (*Postgres, *testdb.Env) {
	t.Helper()
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	p, err := NewPostgres(context.Background(), env.Config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, env
}

func TestIntegrationReserveAndTaken(t *testing.T) {
	p, env := newPostgres(t)
	ctx := context.Background()
	rows := []Row{{CellID: 4580, TimeSlot: 1795000216, RegionID: 14}, {CellID: 4579, TimeSlot: 1795000215, RegionID: 14}}

	if err := p.Reserve(ctx, 0, Request{TxnID: "t-1", DroneID: 1, Rows: rows, LockTimeout: 100 * time.Millisecond}); err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	if n := testdb.Count(t, env.Shards[0], `SELECT count(*) FROM reservations WHERE txn_id = 't-1'`); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}

	// Same (cell, slot) again: unique_violation with the cell and slot parsed.
	err := p.Reserve(ctx, 0, Request{TxnID: "t-2", DroneID: 2, Rows: rows[:1], LockTimeout: 100 * time.Millisecond})
	var taken *TakenError
	if !errors.As(err, &taken) {
		t.Fatalf("got %v, want *TakenError", err)
	}
	if taken.CellID != 4580 || taken.TimeSlot != 1795000216 {
		t.Errorf("parsed cell %d slot %d", taken.CellID, taken.TimeSlot)
	}
	// All-or-nothing: a partly conflicting request leaves no rows behind.
	err = p.Reserve(ctx, 0, Request{TxnID: "t-3", DroneID: 3, Rows: []Row{{CellID: 1, TimeSlot: 5, RegionID: 0}, rows[1]}, LockTimeout: 100 * time.Millisecond})
	if !errors.As(err, &taken) {
		t.Fatalf("got %v, want *TakenError", err)
	}
	if n := testdb.Count(t, env.Shards[0], `SELECT count(*) FROM reservations WHERE txn_id = 't-3'`); n != 0 {
		t.Errorf("partial rows left behind: %d", n)
	}
}

func TestIntegrationLockTimeout(t *testing.T) {
	p, env := newPostgres(t)
	ctx := context.Background()

	// Hold (7, 100) in an open, uncommitted transaction.
	holder, err := env.Shards[0].Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id) VALUES (7, 100, 0, 1, 'holder')`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	err = p.Reserve(ctx, 0, Request{TxnID: "waiter", DroneID: 2, Rows: []Row{{CellID: 7, TimeSlot: 100, RegionID: 0}}, LockTimeout: 50 * time.Millisecond})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("got %v, want ErrLockTimeout", err)
	}
	if elapsed < 45*time.Millisecond || elapsed > 150*time.Millisecond {
		t.Errorf("lock timeout took %v, want about 50-150ms", elapsed)
	}
}

func TestIntegrationContextCanceled(t *testing.T) {
	p, env := newPostgres(t)
	holder, err := env.Shards[0].Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(context.Background(), `INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id) VALUES (8, 100, 0, 1, 'holder')`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err = p.Reserve(ctx, 0, Request{TxnID: "w", DroneID: 2, Rows: []Row{{CellID: 8, TimeSlot: 100, RegionID: 0}}, LockTimeout: 5 * time.Second})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want context.DeadlineExceeded", err)
	}
	var se *ShardError
	if errors.As(err, &se) {
		t.Error("a timeout must not be reported as a ShardError")
	}
}
