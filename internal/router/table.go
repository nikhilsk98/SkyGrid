package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
)

// MigratingError means the region is being moved between shards; the
// coordinator answers 503 "region <N> is migrating" (docs/api.md).
type MigratingError struct{ Region int }

func (e *MigratingError) Error() string { return fmt.Sprintf("region %d is migrating", e.Region) }

// ErrUnknownRegion means the routing table has no row for a region.
var ErrUnknownRegion = errors.New("router: region not in routing table")

// Loader reads the routing table. *metadata.Client implements it.
type Loader interface {
	LoadRouting(ctx context.Context) (metadata.Routing, error)
	RoutingVersion(ctx context.Context) (int64, error)
}

// snapshot is an immutable copy of the routing table.
type snapshot struct {
	version   int64
	placement string
	shard     []int  // index = region_id
	migrating []bool // index = region_id
}

// TableRouter routes regions with a cached copy of routing_table. ShardFor
// never touches the database; Run reloads the cache whenever
// routing_version changes.
type TableRouter struct {
	loader    Loader
	regions   int
	validShrd map[int]bool
	log       *slog.Logger
	cur       atomic.Pointer[snapshot]
}

// NewTableRouter loads the routing table once. It fails if the table does not
// cover every region 0..regions-1 or names a shard not in validShards.
func NewTableRouter(ctx context.Context, l Loader, regions int, validShards []int, log *slog.Logger) (*TableRouter, error) {
	t := &TableRouter{loader: l, regions: regions, validShrd: map[int]bool{}, log: log}
	for _, s := range validShards {
		t.validShrd[s] = true
	}
	if err := t.Reload(ctx); err != nil {
		return nil, err
	}
	return t, nil
}

// Reload reads the whole table and swaps it in if it is valid.
func (t *TableRouter) Reload(ctx context.Context) error {
	r, err := t.loader.LoadRouting(ctx)
	if err != nil {
		return err
	}
	s := &snapshot{version: r.Version, placement: r.Placement, shard: make([]int, t.regions), migrating: make([]bool, t.regions)}
	seen := make([]bool, t.regions)
	for _, rr := range r.Regions {
		if rr.RegionID < 0 || rr.RegionID >= t.regions {
			return fmt.Errorf("router: routing table has region %d, grid has %d regions", rr.RegionID, t.regions)
		}
		if !t.validShrd[rr.ShardID] {
			return fmt.Errorf("router: region %d is on shard %d, which is not configured", rr.RegionID, rr.ShardID)
		}
		s.shard[rr.RegionID] = rr.ShardID
		s.migrating[rr.RegionID] = rr.Status == metadata.StatusMigrating
		seen[rr.RegionID] = true
	}
	for r, ok := range seen {
		if !ok {
			return fmt.Errorf("router: region %d missing from routing table", r)
		}
	}
	t.cur.Store(s)
	return nil
}

// ShardFor returns the shard that owns region.
func (t *TableRouter) ShardFor(_ context.Context, region int) (int, error) {
	s := t.cur.Load()
	if region < 0 || region >= len(s.shard) {
		return 0, fmt.Errorf("%w: %d", ErrUnknownRegion, region)
	}
	if s.migrating[region] {
		return 0, &MigratingError{Region: region}
	}
	return s.shard[region], nil
}

// Version returns the cached routing version and placement name.
func (t *TableRouter) Version() (int64, string) {
	s := t.cur.Load()
	return s.version, s.placement
}

// Run checks routing_version every interval and reloads the table when it
// changed, until ctx ends. A failed check or reload keeps the old snapshot.
func (t *TableRouter) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		v, err := t.loader.RoutingVersion(ctx)
		if err != nil {
			t.log.Warn("routing version check failed; keeping cached table", slog.Any("error", err))
			continue
		}
		if old, _ := t.Version(); v == old {
			continue
		}
		if err := t.Reload(ctx); err != nil {
			t.log.Warn("routing reload failed; keeping cached table", slog.Any("error", err))
			continue
		}
		nv, placement := t.Version()
		t.log.Info("routing table reloaded", slog.Int64("version", nv), slog.String("placement", placement))
	}
}

var _ Router = (*TableRouter)(nil)
