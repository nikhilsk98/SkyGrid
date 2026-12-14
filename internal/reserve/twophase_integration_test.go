package reserve

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

// Two coordinators send overlapping cross-shard requests at once on 4 real
// shards with the scattered placement. Afterwards nothing may be left
// prepared, every reservation must be all-or-nothing and the checker clean.
func TestIntegrationTwoCoordinatorsCrossShard(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	ctx := context.Background()
	meta, err := metadata.New(ctx, env.Config.Metadata.DSN, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt, err := router.NewTableRouter(ctx, meta, 20, []int{0, 1, 2, 3}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	svcA, g := newRealServiceAs(t, env, 5, "coord-a", rt)
	svcB, _ := newRealServiceAs(t, env, 5, "coord-b", rt)
	start := currentSlot(t, env.Config.Grid.SlotDuration()) + 30

	// Every path runs along y = 30 from x = 0 eastwards (regions 5..9, which
	// scattered placement spreads over all 4 shards), then down; they share
	// the first cells at the same slot, so they contend on every shard.
	const n = 80
	results := make([]Result, n)
	var wg sync.WaitGroup
	for i := range n {
		svc := svcA
		if i%2 == 1 {
			svc = svcB
		}
		wg.Go(func() {
			results[i] = svc.Reserve(ctx, Request{
				DroneID:   i + 1,
				From:      grid.Point{X: i % 3, Y: 30},
				To:        grid.Point{X: 60 + i%40, Y: 40 + i%20},
				StartSlot: start,
			})
		})
	}
	wg.Wait()

	reserved, cross := 0, 0
	for _, r := range results {
		switch r.Outcome {
		case Reserved:
			reserved++
			if r.CrossShard {
				cross++
			}
		case Conflict:
		default:
			t.Errorf("unexpected outcome %+v", r)
		}
	}
	if reserved == 0 || cross != reserved {
		t.Fatalf("reserved %d, cross-shard %d: want >0 and all cross-shard", reserved, cross)
	}
	for id, pool := range env.Shards {
		if n := testdb.Count(t, pool, `SELECT count(*) FROM pg_prepared_xacts WHERE database = current_database()`); n != 0 {
			t.Errorf("shard %d: %d prepared transactions left", id, n)
		}
	}
	if n := testdb.Count(t, env.Meta, `SELECT count(*) FROM decision_log WHERE decision = 'COMMIT'`); n < reserved {
		t.Errorf("%d COMMIT decisions for %d cross-shard reservations", n, reserved)
	}
	assertCheckerClean(t, env, g)
	t.Logf("%d/%d reserved (all cross-shard)", reserved, n)
}
