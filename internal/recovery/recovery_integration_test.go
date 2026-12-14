package recovery

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/reserve"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type rig struct {
	env  *testdb.Env
	st   *store.Postgres
	meta *metadata.Client
	res  *Resolver
}

func newRig(t *testing.T) *rig {
	t.Helper()
	env := testdb.NewEnv(t)
	ctx := context.Background()
	st, err := store.NewPostgres(ctx, env.Config, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	meta, err := metadata.New(ctx, env.Config.Metadata.DSN, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(meta.Close)
	return &rig{env: env, st: st, meta: meta, res: &Resolver{Store: st, Decisions: meta, MinAge: 0, Log: quiet}}
}

// uniq makes a txn ID unique across test runs: prepared-transaction GIDs
// are cluster-wide in Postgres, not per database.
func uniq(t *testing.T, base string) string {
	t.Helper()
	return fmt.Sprintf("%s-%d-%06d", base, time.Now().UnixMilli(), rand.IntN(1_000_000))
}

func (r *rig) prepare(t *testing.T, txn string, shards ...int) {
	t.Helper()
	// Never leave a prepared transaction behind: it would block dropping
	// the throwaway database and reserve its GID cluster-wide.
	t.Cleanup(func() {
		for _, sh := range shards {
			_ = r.st.RollbackPrepared(context.Background(), sh, txnid.GID(txn))
		}
	})
	for i, sh := range shards {
		rows := []store.Row{{CellID: 100 + i, TimeSlot: 7, RegionID: 0}}
		if err := r.st.Prepare(context.Background(), sh, txnid.GID(txn), store.Request{TxnID: txn, DroneID: 1, Rows: rows, LockTimeout: time.Second}); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) prepared(t *testing.T) int {
	t.Helper()
	n := 0
	for _, p := range r.env.Shards {
		n += testdb.Count(t, p, `SELECT count(*) FROM pg_prepared_xacts WHERE database = current_database()`)
	}
	return n
}

func (r *rig) rows(t *testing.T, txn string) int {
	t.Helper()
	n := 0
	for _, p := range r.env.Shards {
		n += testdb.Count(t, p, `SELECT count(*) FROM reservations WHERE txn_id = $1`, txn)
	}
	return n
}

func TestIntegrationNoDecisionIsRolledBack(t *testing.T) {
	r := newRig(t)
	txn1 := uniq(t, "c1")
	r.prepare(t, txn1, 0, 2)
	st := r.res.ScanOnce(context.Background())
	if st.Found != 2 || st.RolledBack != 2 || st.Committed != 0 || st.Errors != 0 {
		t.Fatalf("stats %+v", st)
	}
	d, found, _ := r.meta.GetDecision(context.Background(), txn1)
	if !found || d != metadata.DecisionAbort {
		t.Fatalf("decision %q found %v", d, found)
	}
	by := ""
	_ = r.env.Meta.QueryRow(context.Background(), `SELECT decided_by FROM decision_log WHERE txn_id = $1`, txn1).Scan(&by)
	if by != metadata.DecidedByRecovery {
		t.Errorf("decided_by %q", by)
	}
	if r.prepared(t) != 0 || r.rows(t, txn1) != 0 {
		t.Error("rolled-back transaction left rows or prepared state")
	}
	// Idempotent: a second scan finds nothing.
	if st := r.res.ScanOnce(context.Background()); st.Found != 0 {
		t.Errorf("second scan %+v", st)
	}
}

func TestIntegrationLoggedCommitIsCommitted(t *testing.T) {
	r := newRig(t)
	txn2 := uniq(t, "c1")
	r.prepare(t, txn2, 1, 3)
	if _, err := r.meta.InsertDecision(context.Background(), txn2, metadata.DecisionCommit, []int{1, 3}, "c-1"); err != nil {
		t.Fatal(err)
	}
	st := r.res.ScanOnce(context.Background())
	if st.Committed != 2 || st.RolledBack != 0 {
		t.Fatalf("stats %+v", st)
	}
	if r.prepared(t) != 0 || r.rows(t, txn2) != 2 {
		t.Error("committed transaction not fully visible")
	}
}

func TestIntegrationYoungPreparedIsLeftAlone(t *testing.T) {
	r := newRig(t)
	txn3 := uniq(t, "c1")
	r.prepare(t, txn3, 0)
	r.res.MinAge = time.Hour
	if st := r.res.ScanOnce(context.Background()); st.Found != 0 {
		t.Fatalf("stats %+v", st)
	}
	if r.prepared(t) != 1 {
		t.Fatal("young prepared transaction touched")
	}
}

// The decision race: recovery runs between the coordinator's prepares and
// its COMMIT insert, claims ABORT first, and the coordinator must then abort
// (and retry with a new txn id) instead of committing.
func TestIntegrationRecoveryWinsTheRace(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	g, _ := grid.FromConfig(r.env.Config.Grid)
	rt, err := router.NewTableRouter(ctx, r.meta, g.RegionCount(), []int{0, 1, 2, 3}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := txnid.NewGenerator("race", nil)
	co := r.env.Config.Coordinator
	var raced []string
	svc, err := reserve.New(reserve.Deps{
		Grid: g, Router: rt, Store: r.st, Flights: r.meta, IDs: ids, Clock: time.Now,
		RandN: rand.Int64N, Log: quiet, Decisions: r.meta, CoordinatorID: "race",
		Hooks: reserve.Hooks{AfterPrepare: func(txn string) {
			if len(raced) == 0 { // only the first attempt
				raced = append(raced, txn)
				r.res.ScanOnce(ctx)
			}
		}},
		Settings: reserve.Settings{
			MaxAttempts: 3, LockTimeout: co.LockTimeout(), BackoffBase: co.BackoffBase(), BackoffMax: co.BackoffMax(),
			RequestTimeout: co.RequestTimeout(), SlotDuration: r.env.Config.Grid.SlotDuration(),
			MaxFutureSlots: int64(co.MaxFutureSlots), ClockSkewToleranceSlots: int64(co.ClockSkewToleranceSlots),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	now, _ := grid.SlotAt(time.Now(), r.env.Config.Grid.SlotDuration())
	res := svc.Reserve(ctx, reserve.Request{DroneID: 9, From: grid.Point{X: 3, Y: 10}, To: grid.Point{X: 80, Y: 62}, StartSlot: now + 20})
	if res.Outcome != reserve.Reserved || res.Attempts != 2 || !res.CrossShard {
		t.Fatalf("got %+v", res)
	}
	d, _, _ := r.meta.GetDecision(ctx, raced[0])
	if d != metadata.DecisionAbort || r.rows(t, raced[0]) != 0 {
		t.Fatalf("raced txn %s: decision %q, %d rows", raced[0], d, r.rows(t, raced[0]))
	}
	if r.prepared(t) != 0 {
		t.Fatal("prepared transactions left")
	}
	report, err := checker.Check(ctx, g, r.env.Meta, r.env.Shards, 5)
	if err != nil || !report.OK {
		t.Fatalf("checker: %v %+v", err, report)
	}
}
