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
}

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
