package reserve

import (
	"context"
	"io"
	"log/slog"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// skipUnlessIntegration skips unless SKYGRID_INTEGRATION=1.
func skipUnlessIntegration(t *testing.T) { t.Helper(); testdb.SkipUnlessIntegration(t) }

// newRealService wires a Service to throwaway databases, exactly like
// cmd/coordinator does.
func newRealService(t *testing.T, env *testdb.Env, maxAttempts int) (*Service, *grid.Grid) {
	t.Helper()
	return newRealServiceAs(t, env, maxAttempts, "itest", router.SingleShardRouter{})
}

// newRealServiceAs is newRealService with a coordinator ID and router.
func newRealServiceAs(t *testing.T, env *testdb.Env, maxAttempts int, coordID string, rt router.Router) (*Service, *grid.Grid) {
	t.Helper()
	cfg := env.Config
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.NewPostgres(context.Background(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	meta, err := metadata.New(context.Background(), cfg.Metadata.DSN, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(meta.Close)
	ids, err := txnid.NewGenerator(coordID, nil)
	if err != nil {
		t.Fatal(err)
	}
	co := cfg.Coordinator
	svc, err := New(Deps{
		Grid: g, Router: rt, Store: st, Flights: meta, IDs: ids,
		Clock: time.Now, RandN: rand.Int64N, Log: log, Decisions: meta, CoordinatorID: coordID,
		Settings: Settings{
			MaxAttempts: maxAttempts, LockTimeout: co.LockTimeout(), BackoffBase: co.BackoffBase(),
			BackoffMax: co.BackoffMax(), RequestTimeout: co.RequestTimeout(), SlotDuration: cfg.Grid.SlotDuration(),
			MaxFutureSlots: int64(co.MaxFutureSlots), ClockSkewToleranceSlots: int64(co.ClockSkewToleranceSlots),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, g
}

// reserveConcurrently sends 50 overlapping requests at once. Every path
// starts at (10, 10) at the same slot, so that first (cell, slot) is
// contested by all 50; the destinations differ so the paths overlap in part.
func reserveConcurrently(t *testing.T, svc *Service, startSlot int64) []Result {
	t.Helper()
	const n = 50
	results := make([]Result, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			req := Request{
				DroneID:   i + 1,
				From:      grid.Point{X: 10, Y: 10},
				To:        grid.Point{X: 30 + i%20, Y: 10 + i/20},
				StartSlot: startSlot,
			}
			results[i] = svc.Reserve(context.Background(), req)
		})
	}
	wg.Wait()
	return results
}

func currentSlot(t *testing.T, slotDuration time.Duration) int64 {
	t.Helper()
	s, err := grid.SlotAt(time.Now(), slotDuration)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIntegrationExactlyOneWins(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	svc, g := newRealService(t, env, 1) // no retries: only one can get the first cell
	start := currentSlot(t, env.Config.Grid.SlotDuration()) + 30

	results := reserveConcurrently(t, svc, start)
	reserved := 0
	for _, r := range results {
		switch r.Outcome {
		case Reserved:
			reserved++
		case Conflict:
		default:
			t.Errorf("unexpected outcome %v: %+v", r.Outcome, r)
		}
	}
	if reserved != 1 {
		t.Errorf("%d requests reserved the contested first cell, want exactly 1", reserved)
	}

	first, _ := g.CellID(grid.Point{X: 10, Y: 10})
	if n := testdb.Count(t, env.Shards[0], `SELECT count(*) FROM reservations WHERE cell_id = $1 AND time_slot = $2`, int(first), start); n != 1 {
		t.Errorf("contested (cell, slot) has %d rows, want 1", n)
	}
	assertCheckerClean(t, env, g)
}

func TestIntegrationConcurrentWithRetriesIsSafe(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	svc, g := newRealService(t, env, 5)
	start := currentSlot(t, env.Config.Grid.SlotDuration()) + 30

	results := reserveConcurrently(t, svc, start)
	reserved, delayed := 0, 0
	for _, r := range results {
		if r.Outcome == Reserved {
			reserved++
			if r.StartSlot > start {
				delayed++
			}
		} else if r.Outcome != Conflict {
			t.Errorf("unexpected outcome %+v", r)
		}
	}
	// Slots start..start+4 for the first cell: at most 5 can win, at least 1 must.
	if reserved < 1 || reserved > 5 {
		t.Errorf("reserved %d, want 1..5", reserved)
	}
	if reserved > 1 && delayed == 0 {
		t.Error("several winners but none delayed: retries did not move start_slot")
	}
	first, _ := g.CellID(grid.Point{X: 10, Y: 10})
	for s := start; s < start+5; s++ {
		if n := testdb.Count(t, env.Shards[0], `SELECT count(*) FROM reservations WHERE cell_id = $1 AND time_slot = $2`, int(first), s); n > 1 {
			t.Errorf("slot %d has %d rows", s, n)
		}
	}
	assertCheckerClean(t, env, g)
}

func assertCheckerClean(t *testing.T, env *testdb.Env, g *grid.Grid) {
	t.Helper()
	report, err := checker.Check(context.Background(), g, env.Meta, env.Shards, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || report.ExitCode() != checker.ExitClean {
		t.Errorf("checker found violations: %+v", report.Violations)
	}
	if len(report.Warnings) != 0 {
		t.Errorf("checker warnings (every reservation should have a flight): %+v", report.Warnings)
	}
}
