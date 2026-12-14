package sim

import (
	"bytes"
	"context"
	"encoding/csv"
	"math"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

func testGrid(t *testing.T) *grid.Grid {
	t.Helper()
	g, err := grid.New(100, 100, 5, 4)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func items(t *testing.T, cfg WorkloadConfig, n int) []Item {
	t.Helper()
	w, err := NewWorkload(testGrid(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]Item, n)
	for i := range out {
		out[i] = w.Next()
	}
	return out
}

func TestWorkloadDeterministicForSeed(t *testing.T) {
	cfg := WorkloadConfig{Drones: 1000, CrossRegionRatio: 0.25, HotSpot: true, Seed: 42}
	a, b := items(t, cfg, 500), items(t, cfg, 500)
	if !reflect.DeepEqual(a, b) {
		t.Error("same seed gave different sequences")
	}
	cfg.Seed = 43
	if reflect.DeepEqual(a, items(t, cfg, 500)) {
		t.Error("different seeds gave the same sequence")
	}
}

func TestWorkloadRanges(t *testing.T) {
	g := testGrid(t)
	for _, it := range items(t, WorkloadConfig{Drones: 7, CrossRegionRatio: 0.5, Seed: 1}, 5000) {
		if it.DroneID < 1 || it.DroneID > 7 {
			t.Fatalf("drone id %d out of [1, 7]", it.DroneID)
		}
		if !g.Contains(it.From) || !g.Contains(it.To) {
			t.Fatalf("point outside grid: %+v", it)
		}
	}
}

func TestSameAndCrossRegionRule(t *testing.T) {
	g := testGrid(t)
	for _, ratio := range []float64{0, 1} {
		for _, it := range items(t, WorkloadConfig{Drones: 10, CrossRegionRatio: ratio, Seed: 7}, 5000) {
			from, _ := g.RegionOf(it.From)
			to, _ := g.RegionOf(it.To)
			if ratio == 0 && from != to {
				t.Fatalf("ratio 0: from region %d, to region %d", from, to)
			}
			if ratio == 1 && from == to {
				t.Fatalf("ratio 1: same region %d", from)
			}
		}
	}
	// A middle ratio gives roughly that fraction of cross-region requests.
	cross := 0
	const n = 10000
	for _, it := range items(t, WorkloadConfig{Drones: 10, CrossRegionRatio: 0.25, Seed: 9}, n) {
		from, _ := g.RegionOf(it.From)
		to, _ := g.RegionOf(it.To)
		if from != to {
			cross++
		}
	}
	if f := float64(cross) / n; math.Abs(f-0.25) > 0.02 {
		t.Errorf("cross fraction %.3f, want about 0.25", f)
	}
}

func TestHotSpotFraction(t *testing.T) {
	g := testGrid(t)
	const n = 10000
	hot := 0
	for _, it := range items(t, WorkloadConfig{Drones: 10, CrossRegionRatio: 0.25, HotSpot: true, Seed: 3}, n) {
		if it.Hot {
			hot++
			if r, _ := g.RegionOf(it.To); r != HotRegion {
				t.Fatalf("hot request to region %d", r)
			}
		}
	}
	if f := float64(hot) / n; math.Abs(f-HotFraction) > 0.02 {
		t.Errorf("hot fraction %.3f, want about %.1f", f, HotFraction)
	}
	for _, it := range items(t, WorkloadConfig{Drones: 10, Seed: 3}, 1000) {
		if it.Hot {
			t.Fatal("hot request without hot-spot mode")
		}
	}
}

func TestPercentile(t *testing.T) {
	v := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	tests := []struct{ p, want float64 }{{50, 5}, {90, 9}, {95, 10}, {99, 10}, {100, 10}, {10, 1}, {1, 1}}
	for _, tt := range tests {
		if got := Percentile(v, tt.p); got != tt.want {
			t.Errorf("p%v = %v, want %v", tt.p, got, tt.want)
		}
	}
	hundred := make([]float64, 100)
	for i := range hundred {
		hundred[i] = float64(i + 1)
	}
	if Percentile(hundred, 95) != 95 || Percentile(hundred, 99) != 99 || Percentile(hundred, 50) != 50 {
		t.Error("1..100 percentiles wrong")
	}
	if Percentile(nil, 50) != 0 || Percentile([]float64{7}, 99) != 7 {
		t.Error("edge cases wrong")
	}
}

// blockingSender holds every request until release is closed.
type blockingSender struct {
	release chan struct{}
	n       atomic.Int64
}

func (b *blockingSender) Send(context.Context, Planned) Response {
	b.n.Add(1)
	<-b.release
	return Response{HTTPCode: 200, Status: StatusReserved, Attempts: 1}
}

func TestRunDropsWhenPoolFull(t *testing.T) {
	w, err := NewWorkload(testGrid(t), WorkloadConfig{Drones: 10, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	s := &blockingSender{release: make(chan struct{})}
	cfg := RunConfig{Rate: 200, Duration: 100 * time.Millisecond, Workers: 2, LeadSlots: 5, SlotDuration: time.Second}
	done := make(chan []Record)
	go func() { done <- Run(context.Background(), cfg, w, s) }()

	// Wait until both workers are busy and the ticker has fired a few more times.
	time.Sleep(200 * time.Millisecond)
	close(s.release)
	recs := <-done

	if len(recs) != 20 {
		t.Fatalf("planned %d, want 20 (200/s for 0.1 s)", len(recs))
	}
	if s.n.Load() != 2 {
		t.Errorf("sender called %d times, want 2 (only 2 workers)", s.n.Load())
	}
	dropped := 0
	for i, r := range recs {
		if r.Seq != i+1 {
			t.Errorf("record %d has seq %d", i, r.Seq)
		}
		if r.Status == StatusDropped {
			dropped++
		}
	}
	if dropped != 18 {
		t.Errorf("dropped %d, want 18", dropped)
	}
}

func TestSummarizeAndCSV(t *testing.T) {
	recs := []Record{
		{Planned: Planned{Seq: 1, RequestedSlot: 100}, Response: Response{HTTPCode: 200, Status: StatusReserved, StartSlot: 100, Attempts: 1}, Latency: 10 * time.Millisecond},
		{Planned: Planned{Seq: 2, RequestedSlot: 100}, Response: Response{HTTPCode: 200, Status: StatusReserved, StartSlot: 102, Attempts: 3}, Latency: 30 * time.Millisecond},
		{Planned: Planned{Seq: 3, RequestedSlot: 100, Item: Item{Hot: true}}, Response: Response{HTTPCode: 409, Status: StatusConflict, Attempts: 5}, Latency: 50 * time.Millisecond},
		{Planned: Planned{Seq: 4}, Response: Response{Status: StatusDropped}},
		{Planned: Planned{Seq: 5}, Response: Response{Status: StatusTransportError, Error: "refused"}, Latency: time.Millisecond},
	}
	s := Summarize("r", nil, time.Unix(0, 0), 2*time.Second, 2.5, recs)
	if s.Planned != 5 || s.Sent != 4 || s.Answered != 3 || s.AchievedRPS != 1.5 || s.HotRequests != 1 {
		t.Errorf("counts: %+v", s)
	}
	if s.Counts[StatusReserved] != 2 || s.Counts[StatusConflict] != 1 || s.Counts[StatusDropped] != 1 || s.Counts[StatusTransportError] != 1 {
		t.Errorf("status counts %v", s.Counts)
	}
	if s.MeanAttempts != 3 || s.MaxAttempts != 5 || s.MeanDelaySlots != 1 || s.MaxDelaySlots != 2 {
		t.Errorf("attempts/delay: %+v", s)
	}
	if !reflect.DeepEqual(s.RetryDistribution, map[string]int{"1": 1, "3": 1, "5": 1}) {
		t.Errorf("retry distribution %v", s.RetryDistribution)
	}
	if s.LatencyReserved.P50 != 10 || s.LatencyReserved.Max != 30 || s.LatencyAll.Max != 50 {
		t.Errorf("latency %+v %+v", s.LatencyAll, s.LatencyReserved)
	}

	var buf bytes.Buffer
	if err := WriteCSV(&buf, recs); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 6 || !reflect.DeepEqual(rows[0], CSVHeader) {
		t.Fatalf("csv rows %v", rows)
	}
	if rows[2][11] != "102" || rows[2][12] != "2" || rows[3][12] != "" {
		t.Errorf("start_slot/delay columns: %v / %v", rows[2], rows[3])
	}
}

func TestCrossShardRatio(t *testing.T) {
	g, err := grid.New(100, 100, 5, 4)
	if err != nil {
		t.Fatal(err)
	}
	shardOf := make([]int, 20)
	for r := range shardOf {
		shardOf[r] = r % 4
	}
	for _, ratio := range []float64{0, 0.5, 1} {
		w, err := NewWorkload(g, WorkloadConfig{Drones: 10, Seed: 3, CrossShardRatio: ratio, ShardOfRegion: shardOf})
		if err != nil {
			t.Fatal(err)
		}
		const n = 10000
		cross := 0
		for range n {
			it := w.Next()
			if w.PathShards(it.From, it.To) > 1 {
				cross++
			}
		}
		got := float64(cross) / n
		if got < ratio-0.03 || got > ratio+0.03 {
			t.Errorf("ratio %v: measured %v", ratio, got)
		}
		if w.Fallbacks != 0 {
			t.Errorf("ratio %v: %d fallbacks", ratio, w.Fallbacks)
		}
	}
	one := make([]int, 20)
	w, _ := NewWorkload(g, WorkloadConfig{Drones: 10, Seed: 3, CrossShardRatio: 1, ShardOfRegion: one})
	w.Next()
	if w.Fallbacks != 1 {
		t.Errorf("one shard: fallbacks %d, want 1", w.Fallbacks)
	}
	if _, err := NewWorkload(g, WorkloadConfig{Drones: 10, CrossShardRatio: 0.5, ShardOfRegion: one[:3]}); err == nil {
		t.Error("short shard map accepted")
	}
}
