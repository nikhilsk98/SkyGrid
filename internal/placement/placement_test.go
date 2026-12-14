package placement

import "testing"

func TestMapsAssignEveryRegionBalanced(t *testing.T) {
	for _, name := range Names {
		for _, shards := range []int{1, 2, 3, 4, 8, 20} {
			m, err := Map(name, 20, shards)
			if err != nil {
				t.Fatal(err)
			}
			if len(m) != 20 {
				t.Fatalf("%s/%d: %d entries", name, shards, len(m))
			}
			count := make([]int, shards)
			for r, s := range m {
				if s < 0 || s >= shards {
					t.Fatalf("%s/%d: region %d on shard %d", name, shards, r, s)
				}
				count[s]++
			}
			lo, hi := count[0], count[0]
			for _, c := range count {
				lo, hi = min(lo, c), max(hi, c)
			}
			if lo == 0 || hi-lo > 1 {
				t.Errorf("%s/%d: unbalanced %v", name, shards, count)
			}
		}
	}
}

func TestNeighborLayout(t *testing.T) {
	// 5 x 4 regions: 4 shards = rows, 2 shards = halves, 1 shard = all.
	m4, _ := NeighborMap(20, 4)
	for r, s := range m4 {
		if s != r/5 {
			t.Fatalf("4 shards: region %d on %d, want row %d", r, s, r/5)
		}
	}
	m2, _ := NeighborMap(20, 2)
	for r, s := range m2 {
		if s != r/10 {
			t.Fatalf("2 shards: region %d on %d", r, s)
		}
	}
	m1, _ := NeighborMap(20, 1)
	for r, s := range m1 {
		if s != 0 {
			t.Fatalf("1 shard: region %d on %d", r, s)
		}
	}
}

func TestScatteredIsModulo(t *testing.T) {
	m, _ := ScatteredMap(20, 4)
	for r, s := range m {
		if s != r%4 {
			t.Fatalf("region %d on %d", r, s)
		}
	}
}

func TestNeighborHasFewerCrossShardNeighbors(t *testing.T) {
	for _, shards := range []int{2, 4, 8} {
		sc, _ := ScatteredMap(20, shards)
		nb, _ := NeighborMap(20, shards)
		a, b := CrossShardNeighbors(sc, 5, 4), CrossShardNeighbors(nb, 5, 4)
		if b >= a {
			t.Errorf("%d shards: neighbor %d >= scattered %d", shards, b, a)
		}
	}
	one, _ := NeighborMap(20, 1)
	if CrossShardNeighbors(one, 5, 4) != 0 {
		t.Error("1 shard must have no cross-shard neighbors")
	}
}

func TestBadInput(t *testing.T) {
	if _, err := Map("nope", 20, 4); err == nil {
		t.Error("unknown strategy accepted")
	}
	for _, c := range [][2]int{{0, 1}, {20, 0}, {4, 5}} {
		if _, err := ScatteredMap(c[0], c[1]); err == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

func TestFormat(t *testing.T) {
	m, _ := NeighborMap(20, 4)
	want := " 0  0  0  0  0\n 1  1  1  1  1\n 2  2  2  2  2\n 3  3  3  3  3\n"
	if got := Format(m, 5, 4); got != want {
		t.Errorf("got\n%s", got)
	}
}
