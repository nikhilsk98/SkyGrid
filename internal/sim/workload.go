// Package sim is the load generator behind cmd/simulator: a seeded workload
// generator, an open-loop request runner, and the CSV / summary output.
package sim

import (
	"fmt"
	"math/rand/v2"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

// HotRegion is the region that hot-spot traffic is aimed at.
const HotRegion grid.RegionID = 12

// HotFraction is the probability that a request is hot when hot-spot mode is on.
const HotFraction = 0.8

// WorkloadConfig describes the shape of the generated requests.
type WorkloadConfig struct {
	Drones           int     // drone_id is uniform in [1, Drones]
	CrossRegionRatio float64 // probability that `to` is in a different region than `from`
	HotSpot          bool    // aim HotFraction of requests at HotRegion
	Seed             uint64

	// Cross-shard mode is on when ShardOfRegion is set (index = region_id).
	// It replaces CrossRegionRatio: with probability CrossShardRatio the path
	// crosses shards, otherwise it stays inside the origin's region (so on
	// one shard).
	CrossShardRatio float64
	ShardOfRegion   []int
}

// crossShardTries bounds the draws for a cross-shard destination.
const crossShardTries = 50

// Item is one generated request, without its start slot (that depends on
// the wall clock at send time).
type Item struct {
	DroneID  int
	From, To grid.Point
	Hot      bool
}

// Workload generates Items. It is deterministic for a given seed and is NOT
// safe for concurrent use: call Next from one goroutine.
type Workload struct {
	g   *grid.Grid
	cfg WorkloadConfig
	rng *rand.Rand

	// Fallbacks counts cross-shard draws that found no cross-shard
	// destination (for example with one shard) and used the last draw.
	Fallbacks int
}

// NewWorkload returns a generator seeded from cfg.Seed.
func NewWorkload(g *grid.Grid, cfg WorkloadConfig) (*Workload, error) {
	if cfg.Drones < 1 {
		return nil, fmt.Errorf("sim: drones must be >= 1, got %d", cfg.Drones)
	}
	if cfg.CrossRegionRatio < 0 || cfg.CrossRegionRatio > 1 {
		return nil, fmt.Errorf("sim: cross_region_ratio must be in [0, 1], got %v", cfg.CrossRegionRatio)
	}
	if cfg.HotSpot && int(HotRegion) >= g.RegionCount() {
		return nil, fmt.Errorf("sim: hot region %d does not exist (grid has %d regions)", HotRegion, g.RegionCount())
	}
	if cfg.ShardOfRegion != nil && (cfg.CrossShardRatio < 0 || cfg.CrossShardRatio > 1) {
		return nil, fmt.Errorf("sim: cross_shard_ratio must be in [0, 1], got %v", cfg.CrossShardRatio)
	}
	if cfg.ShardOfRegion != nil && len(cfg.ShardOfRegion) != g.RegionCount() {
		return nil, fmt.Errorf("sim: cross-shard mode needs a shard for each of %d regions, got %d", g.RegionCount(), len(cfg.ShardOfRegion))
	}
	// PCG with a fixed second word: the same seed always gives the same stream.
	rng := rand.New(rand.NewPCG(cfg.Seed, 0x5ca1ab1e)) // #nosec G404 -- load generation, not security
	return &Workload{g: g, cfg: cfg, rng: rng}, nil
}

// Next returns the next request in the sequence.
func (w *Workload) Next() Item {
	it := Item{DroneID: 1 + w.rng.IntN(w.cfg.Drones)}
	it.From = w.uniformCell()
	fromRegion, _ := w.g.RegionOf(it.From) // From is always inside the grid

	if w.cfg.HotSpot && w.rng.Float64() < HotFraction {
		it.Hot = true
		it.To = w.cellIn(HotRegion)
		return it
	}
	if w.cfg.ShardOfRegion != nil {
		if w.rng.Float64() < w.cfg.CrossShardRatio {
			it.To = w.crossShardTo(it.From)
		} else {
			it.To = w.cellIn(fromRegion)
		}
		return it
	}
	if w.g.RegionCount() > 1 && w.rng.Float64() < w.cfg.CrossRegionRatio {
		it.To = w.cellIn(w.otherRegion(fromRegion))
	} else {
		it.To = w.cellIn(fromRegion)
	}
	return it
}

func (w *Workload) uniformCell() grid.Point {
	return grid.Point{X: w.rng.IntN(w.g.Width()), Y: w.rng.IntN(w.g.Height())}
}

// cellIn returns a uniform random cell inside region r.
func (w *Workload) cellIn(r grid.RegionID) grid.Point {
	b, _ := w.g.RegionBounds(r) // r is always a valid region here
	return grid.Point{
		X: b.Min.X + w.rng.IntN(b.Max.X-b.Min.X),
		Y: b.Min.Y + w.rng.IntN(b.Max.Y-b.Min.Y),
	}
}

// otherRegion returns a uniform random region different from r.
func (w *Workload) otherRegion(r grid.RegionID) grid.RegionID {
	// Draw from the RegionCount-1 other regions and skip over r.
	o := grid.RegionID(w.rng.IntN(w.g.RegionCount() - 1))
	if o >= r {
		o++
	}
	return o
}

// crossShardTo draws destinations until the L path from `from` touches two
// or more shards.
func (w *Workload) crossShardTo(from grid.Point) grid.Point {
	var to grid.Point
	for range crossShardTries {
		to = w.uniformCell()
		if w.PathShards(from, to) > 1 {
			return to
		}
	}
	w.Fallbacks++
	return to
}

// PathShards returns how many distinct shards the L path from -> to touches
// under the configured ShardOfRegion map.
func (w *Workload) PathShards(from, to grid.Point) int {
	steps, err := w.g.Path(from, to, 0)
	if err != nil {
		return 0
	}
	var seen uint64
	n := 0
	for _, st := range steps {
		r, _ := w.g.RegionOfCell(st.Cell)
		sh := w.cfg.ShardOfRegion[r]
		if seen&(1<<uint(sh)) == 0 { // #nosec G115 -- shard IDs are small
			seen |= 1 << uint(sh) // #nosec G115 -- shard IDs are small
			n++
		}
	}
	return n
}
