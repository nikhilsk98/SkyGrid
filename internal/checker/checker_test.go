package checker

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

func newTestState(t *testing.T) *state {
	t.Helper()
	g, err := grid.New(100, 100, 5, 4)
	if err != nil {
		t.Fatal(err)
	}
	return newState(g, 2)
}

// reserveFlight adds the rows of Path(from, to, slot) for txn on shard 0,
// as the coordinator would.
func reserveFlight(t *testing.T, s *state, txn string, drone int32, from, to grid.Point, slot int64) []grid.Step {
	t.Helper()
	steps, err := s.g.Path(from, to, slot)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range steps {
		r, _ := s.g.RegionOfCell(st.Cell)
		s.addRow(0, int32(st.Cell), st.Slot, int32(r), drone, txn)
	}
	return steps
}

func cellOf(t *testing.T, g *grid.Grid, p grid.Point) int32 {
	t.Helper()
	c, err := g.CellID(p)
	if err != nil {
		t.Fatal(err)
	}
	return int32(c)
}

func count(r *Report, kind string) int {
	for _, f := range append(r.Violations, r.Warnings...) {
		if f.Kind == kind {
			return f.Count
		}
	}
	return 0
}

func TestCleanState(t *testing.T) {
	s := newTestState(t)
	from, to := grid.Point{X: 3, Y: 10}, grid.Point{X: 80, Y: 62}
	steps := reserveFlight(t, s, "t1", 57, from, to, 100)
	s.checkFlight("t1", 57, cellOf(t, s.g, from), cellOf(t, s.g, to), 100, 100+int64(len(steps))-1)
	r := s.finish()
	if !r.OK || r.ExitCode() != ExitClean || len(r.Warnings) != 0 {
		t.Fatalf("report %+v", r)
	}
	if r.Counts.Reservations != 130 || r.Counts.Txns != 1 {
		t.Errorf("counts %+v", r.Counts)
	}
}

func TestDetectsEachViolation(t *testing.T) {
	s := newTestState(t)
	g := s.g
	// Double booking: the same (cell, slot) on shard 0 and shard 1.
	s.addRow(0, 5, 1000, 0, 1, "a")
	s.addRow(1, 5, 1000, 0, 2, "b")
	// Wrong region: cell 99 is region 4.
	s.addRow(0, 99, 1000, 3, 3, "c")
	// Flight with a missing step.
	from, to := grid.Point{X: 0, Y: 0}, grid.Point{X: 3, Y: 0}
	steps := reserveFlight(t, s, "d", 4, from, to, 2000)
	s.checkFlight("d", 4, cellOf(t, g, from), cellOf(t, g, to), 2000, 2000+int64(len(steps))) // wrong end slot too
	// Flight with no rows.
	s.checkFlight("e", 5, 0, 1, 3000, 3001)
	r := s.finish()

	if r.OK || r.ExitCode() != ExitViolations {
		t.Fatalf("report OK: %+v", r)
	}
	for kind, want := range map[string]int{
		KindDoubleBooking: 1, KindWrongRegion: 1, KindFlightNoRows: 1, KindFlightMismatch: 1,
		WarnRowsNoFlight: 3, // a, b, c
	} {
		if got := count(r, kind); got != want {
			t.Errorf("%s: %d, want %d", kind, got, want)
		}
	}
}

func TestFlightMissingStep(t *testing.T) {
	s := newTestState(t)
	from, to := grid.Point{X: 0, Y: 0}, grid.Point{X: 0, Y: 4}
	steps, _ := s.g.Path(from, to, 10)
	for _, st := range steps[:len(steps)-1] { // leave out the last step
		s.addRow(0, int32(st.Cell), st.Slot, 0, 9, "x")
	}
	s.checkFlight("x", 9, cellOf(t, s.g, from), cellOf(t, s.g, to), 10, 14)
	r := s.finish()
	// One "steps not held" and one "row count" finding.
	if got := count(r, KindFlightMismatch); got != 2 {
		t.Errorf("mismatch count %d, want 2: %+v", got, r.Violations)
	}
}

func TestFlightWrongDrone(t *testing.T) {
	s := newTestState(t)
	from, to := grid.Point{X: 0, Y: 0}, grid.Point{X: 2, Y: 0}
	reserveFlight(t, s, "y", 7, from, to, 10)
	s.checkFlight("y", 8, cellOf(t, s.g, from), cellOf(t, s.g, to), 10, 12)
	if got := count(s.finish(), KindFlightMismatch); got != 1 {
		t.Errorf("drone mismatch not reported once: %d", got)
	}
}

func TestExamplesCappedCountsFull(t *testing.T) {
	s := newTestState(t) // max 2 examples
	for i := range 5 {
		s.addRow(0, int32(i), 1, 19, 1, "z") // region 19 is wrong for cells 0..4
	}
	r := s.finish()
	for _, f := range r.Violations {
		if f.Kind == KindWrongRegion && (f.Count != 5 || len(f.Examples) != 2) {
			t.Errorf("wrong_region count %d examples %d", f.Count, len(f.Examples))
		}
	}
	var buf bytes.Buffer
	_ = WriteHuman(&buf, r)
	out := buf.String()
	if !strings.Contains(out, "wrong_region") || !strings.Contains(out, "... and 3 more") || !strings.Contains(out, "RESULT: FAILED (5 violations)") {
		t.Errorf("human report:\n%s", out)
	}
}

// splitFlight puts the first half of a path's rows on shard 0 and the rest
// on shard 1, as a committed cross-shard transaction would.
func splitFlight(t *testing.T, s *state, txn string, skipShard1 bool) {
	t.Helper()
	steps, err := s.g.Path(grid.Point{X: 3, Y: 10}, grid.Point{X: 80, Y: 62}, 100)
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range steps {
		r, _ := s.g.RegionOfCell(st.Cell)
		shard := 0
		if i >= len(steps)/2 {
			if skipShard1 {
				continue
			}
			shard = 1
		}
		s.addRow(shard, int32(st.Cell), st.Slot, int32(r), 7, txn)
	}
}

func TestCommittedCrossShardTxnIsClean(t *testing.T) {
	s := newTestState(t)
	splitFlight(t, s, "x1", false)
	s.checkDecision("x1", "COMMIT", []int32{0, 1})
	r := s.finish()
	if r.ViolationCount() != 0 || r.Counts.CrossShard != 1 || r.Counts.CommitTxns != 1 {
		t.Fatalf("report %+v", r)
	}
}

func TestPartialCommitDetected(t *testing.T) {
	s := newTestState(t)
	splitFlight(t, s, "x2", true) // rows only on shard 0
	s.checkDecision("x2", "COMMIT", []int32{0, 1})
	s.checkDecision("x3", "COMMIT", []int32{2, 3}) // no rows at all
	r := s.finish()
	if count(r, KindPartialCommit) != 2 {
		t.Fatalf("partial commits %d, report %+v", count(r, KindPartialCommit), r)
	}
}

func TestCrossShardRowsWithoutCommitDetected(t *testing.T) {
	s := newTestState(t)
	splitFlight(t, s, "x4", false)
	r := s.finish()
	if count(r, KindCrossNoCommit) != 1 {
		t.Fatalf("report %+v", r)
	}
	s2 := newTestState(t)
	splitFlight(t, s2, "x5", false)
	s2.checkDecision("x5", "ABORT", nil)
	r2 := s2.finish()
	if count(r2, KindAbortedHasRows) != 1 || count(r2, KindCrossNoCommit) != 1 {
		t.Fatalf("report %+v", r2)
	}
}
