// Package placement decides which shard owns each logical region
// (docs/design.md section 8). The functions are pure: cmd/seed writes their
// result into routing_table.
package placement

import (
	"fmt"
	"slices"
)

// Strategy names, as stored in routing_version.placement.
const (
	Scattered = "scattered"
	Neighbor  = "neighbor"
)

// Names lists every strategy.
var Names = []string{Scattered, Neighbor}

// ScatteredMap puts region r on shard r % shards. Horizontal neighbors land
// on different shards, which is the deliberate worst case for cross-shard
// traffic.
func ScatteredMap(regions, shards int) ([]int, error) {
	if err := check(regions, shards); err != nil {
		return nil, err
	}
	m := make([]int, regions)
	for r := range m {
		m[r] = r % shards
	}
	return m, nil
}

// NeighborMap gives each shard one contiguous block of regions in row-major
// order, so adjacent regions mostly share a shard. With the default 5 x 4
// regions: 4 shards = one row each, 2 shards = top and bottom half, 1 shard =
// everything. Block sizes differ by at most one.
func NeighborMap(regions, shards int) ([]int, error) {
	if err := check(regions, shards); err != nil {
		return nil, err
	}
	m := make([]int, regions)
	for r := range m {
		m[r] = r * shards / regions
	}
	return m, nil
}

// Map returns the map for a named strategy.
func Map(name string, regions, shards int) ([]int, error) {
	switch name {
	case Scattered:
		return ScatteredMap(regions, shards)
	case Neighbor:
		return NeighborMap(regions, shards)
	}
	return nil, fmt.Errorf("placement: unknown strategy %q (want one of %v)", name, Names)
}

func check(regions, shards int) error {
	if regions < 1 || shards < 1 {
		return fmt.Errorf("placement: regions (%d) and shards (%d) must be positive", regions, shards)
	}
	if shards > regions {
		return fmt.Errorf("placement: %d shards but only %d regions", shards, regions)
	}
	return nil
}

// CrossShardNeighbors counts pairs of horizontally or vertically adjacent
// regions that sit on different shards: a rough proxy for how many short
// paths become cross-shard.
func CrossShardNeighbors(m []int, cols, rows int) int {
	n := 0
	for y := range rows {
		for x := range cols {
			r := y*cols + x
			if x+1 < cols && m[r] != m[r+1] {
				n++
			}
			if y+1 < rows && m[r] != m[r+cols] {
				n++
			}
		}
	}
	return n
}

// Format renders m as a cols x rows grid of shard IDs, one row per line.
func Format(m []int, cols, rows int) string {
	out := ""
	for y := range rows {
		row := slices.Clone(m[y*cols : (y+1)*cols])
		for x, s := range row {
			if x > 0 {
				out += " "
			}
			out += fmt.Sprintf("%2d", s)
		}
		out += "\n"
	}
	return out
}
