package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

func TestIntegrationPrepareCommitAndRollback(t *testing.T) {
	p, env := newPostgres(t)
	ctx := context.Background()
	rows := []Row{{CellID: 10, TimeSlot: 500, RegionID: 0}, {CellID: 11, TimeSlot: 501, RegionID: 0}}

	if err := p.Prepare(ctx, 1, "skygrid:t-c", Request{TxnID: "t-c", DroneID: 1, Rows: rows, LockTimeout: 100 * time.Millisecond}); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if n := testdb.Count(t, env.Shards[1], `SELECT count(*) FROM reservations WHERE txn_id = 't-c'`); n != 0 {
		t.Fatalf("prepared rows visible: %d", n)
	}
	gids, err := p.PreparedGIDs(ctx, 1, 0)
	if err != nil || len(gids) != 1 || gids[0] != "skygrid:t-c" {
		t.Fatalf("prepared gids %v %v", gids, err)
	}

	// While prepared, the rows stay locked: another writer times out.
	err = p.Reserve(ctx, 1, Request{TxnID: "w", DroneID: 2, Rows: rows[:1], LockTimeout: 50 * time.Millisecond})
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("writer during prepare: %v", err)
	}

	if err := p.CommitPrepared(ctx, 1, "skygrid:t-c"); err != nil {
		t.Fatalf("commit prepared: %v", err)
	}
	if n := testdb.Count(t, env.Shards[1], `SELECT count(*) FROM reservations WHERE txn_id = 't-c'`); n != 2 {
		t.Fatalf("committed rows: %d", n)
	}
	if err := p.CommitPrepared(ctx, 1, "skygrid:t-c"); !errors.Is(err, ErrNotPrepared) {
		t.Errorf("second commit: %v", err)
	}

	// Rollback leaves nothing; rolling back an unknown GID is fine.
	if err := p.Prepare(ctx, 2, "skygrid:t-r", Request{TxnID: "t-r", DroneID: 3, Rows: rows, LockTimeout: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if err := p.RollbackPrepared(ctx, 2, "skygrid:t-r"); err != nil {
		t.Fatal(err)
	}
	if err := p.RollbackPrepared(ctx, 2, "skygrid:t-r"); err != nil {
		t.Errorf("rollback of unknown gid: %v", err)
	}
	if n := testdb.Count(t, env.Shards[2], `SELECT count(*) FROM reservations`); n != 0 {
		t.Errorf("rows after rollback: %d", n)
	}
	if n := testdb.Count(t, env.Shards[2], `SELECT count(*) FROM pg_prepared_xacts WHERE database = current_database()`); n != 0 {
		t.Errorf("prepared left: %d", n)
	}
}

func TestIntegrationPrepareTakenIsClassified(t *testing.T) {
	p, _ := newPostgres(t)
	ctx := context.Background()
	rows := []Row{{CellID: 20, TimeSlot: 9, RegionID: 0}}
	if err := p.Reserve(ctx, 0, Request{TxnID: "a", DroneID: 1, Rows: rows, LockTimeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	err := p.Prepare(ctx, 0, "skygrid:b", Request{TxnID: "b", DroneID: 2, Rows: rows, LockTimeout: time.Second})
	var taken *TakenError
	if !errors.As(err, &taken) || taken.CellID != 20 {
		t.Fatalf("got %v", err)
	}
	gids, _ := p.PreparedGIDs(ctx, 0, 0)
	if len(gids) != 0 {
		t.Errorf("failed prepare left %v", gids)
	}
}

func TestCheckGID(t *testing.T) {
	for _, bad := range []string{"x", "skygrid:", "skygrid:a'b", "skygrid:a b", "other:t-1"} {
		if checkGID(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := checkGID("skygrid:coord-1-1795000000000-000123"); err != nil {
		t.Error(err)
	}
}
