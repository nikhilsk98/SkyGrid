// Package checker verifies the safety invariants in docs/design.md section 6
// against the live databases:
//
//  1. no (cell_id, time_slot) on more than one shard;
//  2. every row's region_id equals RegionOfCell(cell_id);
//  3. atomicity: the rows of every flight equal exactly
//     Path(from, to, start_slot); a txn with a COMMIT decision has rows on
//     exactly the shards in decision_log.participants; a txn with rows on
//     two or more shards has a COMMIT decision; an ABORTed txn has no rows;
//  4. no leftover skygrid:* prepared transactions.
//
// Reservations without a flights row are warnings, not violations, because
// flights are written best-effort.
//
// Memory: the checker keeps one small entry per reservation row in a map.
// That is fine for Phase 1 sizes (a few million rows).
package checker

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// Violation kinds.
const (
	KindDoubleBooking  = "double_booking"             // same (cell, slot) on two shards
	KindWrongRegion    = "wrong_region"               // region_id != RegionOfCell(cell_id)
	KindFlightMismatch = "flight_path_mismatch"       // flight rows != Path(from, to, start_slot)
	KindFlightNoRows   = "flight_without_rows"        // a flight with zero reservation rows
	KindAbortedHasRows = "aborted_txn_has_rows"       // decision_log ABORT but rows exist
	KindPartialCommit  = "partial_commit"             // COMMIT decision, rows not on exactly its participants
	KindCrossNoCommit  = "cross_shard_without_commit" // rows on 2+ shards but no COMMIT decision
	KindPreparedLeft   = "leftover_prepared_txn"      // skygrid:* in pg_prepared_xacts
)

// WarnRowsNoFlight is the only warning kind: a txn with rows but no flights row.
const WarnRowsNoFlight = "reservations_without_flight"

// DefaultMaxExamples is how many examples are kept per kind by default.
const DefaultMaxExamples = 20

// Queries. Each one is streamed row by row.
const (
	reservationsQuery = `SELECT cell_id, time_slot, region_id, drone_id, txn_id FROM reservations`
	flightsQuery      = `SELECT txn_id, drone_id, from_cell, to_cell, start_slot, end_slot FROM flights`
	decisionsQuery    = `SELECT txn_id, decision, participants FROM decision_log`
	// pg_prepared_xacts is cluster-wide, so only look at this database.
	preparedQuery = `SELECT gid FROM pg_prepared_xacts WHERE gid LIKE $1 AND database = current_database()`
)

// preparedLikePattern matches every SkyGrid GID.
const preparedLikePattern = txnid.GIDPrefix + "%"

// violationOrder fixes the order kinds are reported in.
var violationOrder = []string{
	KindDoubleBooking, KindWrongRegion, KindFlightMismatch, KindFlightNoRows, KindAbortedHasRows,
	KindPartialCommit, KindCrossNoCommit, KindPreparedLeft,
}

// Finding is every occurrence of one kind of problem: the full count and up
// to MaxExamples examples.
type Finding struct {
	Kind     string   `json:"kind"`
	Count    int      `json:"count"`
	Examples []string `json:"examples"`
}

// Counts summarizes what was scanned.
type Counts struct {
	Shards       int `json:"shards"`
	Reservations int `json:"reservations"`
	Txns         int `json:"txns"`
	Flights      int `json:"flights"`
	AbortedTxns  int `json:"aborted_txns"`
	CommitTxns   int `json:"commit_txns"`
	CrossShard   int `json:"cross_shard_txns"`
}

// Report is the result of one check.
type Report struct {
	OK         bool      `json:"ok"`
	Violations []Finding `json:"violations"`
	Warnings   []Finding `json:"warnings"`
	Counts     Counts    `json:"counts"`
	DurationMS int64     `json:"duration_ms"`
}

// ViolationCount is the total number of violations of every kind.
func (r *Report) ViolationCount() int {
	n := 0
	for _, f := range r.Violations {
		n += f.Count
	}
	return n
}

// Exit codes of cmd/checker.
const (
	ExitClean      = 0
	ExitViolations = 1
	ExitError      = 2
)

// ExitCode returns ExitClean or ExitViolations for a completed check.
func (r *Report) ExitCode() int {
	if r.ViolationCount() > 0 {
		return ExitViolations
	}
	return ExitClean
}

// cellSlot identifies one reservation.
type cellSlot struct {
	cell int32
	slot int64
}

// owner is who holds a (cell, slot): which shard and which txn (an index
// into state.txns, to keep the map small).
type owner struct {
	shard int
	txn   int32
}

// txnInfo aggregates the rows of one txn across all shards.
type txnInfo struct {
	id        string
	rows      int
	droneID   int32
	mixed     bool // rows disagree on drone_id
	hasFlight bool
	shards    uint64 // bit i set = has rows on shard i
	committed bool   // decision_log says COMMIT
}

// state is everything learned while scanning.
type state struct {
	g        *grid.Grid
	max      int
	findings map[string]*Finding
	owners   map[cellSlot]owner
	txnIndex map[string]int32
	txns     []txnInfo
	counts   Counts
}

func (s *state) add(kind, format string, args ...any) {
	f := s.findings[kind]
	if f == nil {
		f = &Finding{Kind: kind, Examples: []string{}}
		s.findings[kind] = f
	}
	f.Count++
	if len(f.Examples) < s.max {
		f.Examples = append(f.Examples, fmt.Sprintf(format, args...))
	}
}

// Check scans the metadata DB and every shard and returns the report. An
// error means the check could not run (for example a shard is unreachable);
// the caller should exit with ExitError.
//
// shards must contain every configured shard ID.
func Check(ctx context.Context, g *grid.Grid, meta *pgxpool.Pool, shards map[int]*pgxpool.Pool, maxExamples int) (*Report, error) {
	start := time.Now()
	s := newState(g, maxExamples)

	ids := make([]int, 0, len(shards))
	for id := range shards {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	s.counts.Shards = len(ids)

	for _, id := range ids {
		if err := s.scanShard(ctx, id, shards[id]); err != nil {
			return nil, fmt.Errorf("checker: shard %d: %w", id, err)
		}
		if err := s.scanPrepared(ctx, id, shards[id]); err != nil {
			return nil, fmt.Errorf("checker: shard %d: %w", id, err)
		}
	}
	if err := s.scanFlights(ctx, meta); err != nil {
		return nil, fmt.Errorf("checker: metadata: %w", err)
	}
	if err := s.scanDecisions(ctx, meta); err != nil {
		return nil, fmt.Errorf("checker: metadata: %w", err)
	}

	r := s.finish()
	r.DurationMS = time.Since(start).Milliseconds()
	return r, nil
}

func newState(g *grid.Grid, maxExamples int) *state {
	return &state{
		g:        g,
		max:      max(maxExamples, 0),
		findings: map[string]*Finding{},
		owners:   map[cellSlot]owner{},
		txnIndex: map[string]int32{},
	}
}

// finish adds the warnings and builds the report (without its duration).
func (s *state) finish() *Report {
	// Rows with no flights row are only a warning (flights are best-effort).
	for _, t := range s.txns {
		if !t.hasFlight {
			s.add(WarnRowsNoFlight, "txn %s has %d rows but no flights row", t.id, t.rows)
		}
	}
	s.counts.Txns = len(s.txns)
	// Rows on two or more shards can only come from COMMIT PREPARED, which
	// needs a COMMIT decision first.
	for _, t := range s.txns {
		if t.shards&(t.shards-1) != 0 {
			s.counts.CrossShard++
			if !t.committed {
				s.add(KindCrossNoCommit, "txn %s has rows on shards %v but no COMMIT decision", t.id, shardList(t.shards))
			}
		}
	}

	r := &Report{Counts: s.counts, Violations: []Finding{}, Warnings: []Finding{}}
	for _, kind := range violationOrder {
		f := s.findings[kind]
		if f == nil {
			f = &Finding{Kind: kind, Examples: []string{}}
		}
		r.Violations = append(r.Violations, *f)
	}
	if f := s.findings[WarnRowsNoFlight]; f != nil {
		r.Warnings = append(r.Warnings, *f)
	}
	r.OK = r.ViolationCount() == 0
	return r
}

// scanShard streams every reservation row of one shard. It checks the region
// of every row, detects (cell, slot) pairs already seen on another shard,
// and aggregates rows per txn.
func (s *state) scanShard(ctx context.Context, shardID int, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, reservationsQuery)
	if err != nil {
		return err
	}
	defer rows.Close()

	var cell, region, drone int32
	var slot int64
	var txn string
	for rows.Next() {
		if err := rows.Scan(&cell, &slot, &region, &drone, &txn); err != nil {
			return err
		}
		s.addRow(shardID, cell, slot, region, drone, txn)
	}
	return rows.Err()
}

// addRow records one reservation row read from shard shardID.
func (s *state) addRow(shardID int, cell int32, slot int64, region, drone int32, txn string) {
	s.counts.Reservations++

	want, err := s.g.RegionOfCell(grid.CellID(cell))
	switch {
	case err != nil:
		s.add(KindWrongRegion, "shard %d: cell %d slot %d is outside the grid (txn %s)", shardID, cell, slot, txn)
	case int32(want) != region: // #nosec G115 -- region IDs are small
		s.add(KindWrongRegion, "shard %d: cell %d slot %d has region_id %d, want %d (txn %s)", shardID, cell, slot, region, want, txn)
	}

	idx := s.txnIdx(txn, drone)
	t := &s.txns[idx]
	t.rows++
	if shardID >= 0 && shardID < 64 {
		t.shards |= 1 << uint(shardID)
	}
	if t.droneID != drone {
		t.mixed = true
	}

	key := cellSlot{cell, slot}
	if prev, seen := s.owners[key]; seen {
		// The primary key prevents duplicates within one shard, so this
		// is always a cross-shard double booking.
		s.add(KindDoubleBooking, "cell %d slot %d is on shard %d (txn %s) and shard %d (txn %s)",
			cell, slot, prev.shard, s.txns[prev.txn].id, shardID, txn)
		return
	}
	s.owners[key] = owner{shard: shardID, txn: idx}
}

func (s *state) txnIdx(txn string, drone int32) int32 {
	if idx, ok := s.txnIndex[txn]; ok {
		return idx
	}
	idx := int32(len(s.txns)) // #nosec G115 -- far fewer than 2^31 txns in Phase 1
	s.txnIndex[txn] = idx
	s.txns = append(s.txns, txnInfo{id: txn, droneID: drone})
	return idx
}

// scanPrepared reports every skygrid:* prepared transaction on a shard.
func (s *state) scanPrepared(ctx context.Context, shardID int, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, preparedQuery, preparedLikePattern)
	if err != nil {
		return err
	}
	defer rows.Close()
	var gid string
	for rows.Next() {
		if err := rows.Scan(&gid); err != nil {
			return err
		}
		s.add(KindPreparedLeft, "shard %d: prepared transaction %q", shardID, gid)
	}
	return rows.Err()
}

// scanFlights checks every flight against the rows its txn holds.
func (s *state) scanFlights(ctx context.Context, meta *pgxpool.Pool) error {
	rows, err := meta.Query(ctx, flightsQuery)
	if err != nil {
		return err
	}
	defer rows.Close()

	var txn string
	var drone, fromCell, toCell int32
	var startSlot, endSlot int64
	for rows.Next() {
		if err := rows.Scan(&txn, &drone, &fromCell, &toCell, &startSlot, &endSlot); err != nil {
			return err
		}
		s.counts.Flights++
		s.checkFlight(txn, drone, fromCell, toCell, startSlot, endSlot)
	}
	return rows.Err()
}

func (s *state) checkFlight(txn string, drone, fromCell, toCell int32, startSlot, endSlot int64) {
	idx, hasRows := s.txnIndex[txn]
	if !hasRows {
		s.add(KindFlightNoRows, "flight %s (drone %d) has no reservation rows on any shard", txn, drone)
		return
	}
	t := &s.txns[idx]
	t.hasFlight = true

	from, err1 := s.g.PointOf(grid.CellID(fromCell))
	to, err2 := s.g.PointOf(grid.CellID(toCell))
	if err1 != nil || err2 != nil {
		s.add(KindFlightMismatch, "flight %s: from_cell %d / to_cell %d outside the grid", txn, fromCell, toCell)
		return
	}
	path, err := s.g.Path(from, to, startSlot)
	if err != nil {
		s.add(KindFlightMismatch, "flight %s: cannot compute path: %v", txn, err)
		return
	}

	if want := startSlot + int64(len(path)) - 1; endSlot != want {
		s.add(KindFlightMismatch, "flight %s: end_slot %d, path says %d", txn, endSlot, want)
	}
	if t.mixed || t.droneID != drone {
		s.add(KindFlightMismatch, "flight %s: drone_id %d, but its rows have drone_id %d (mixed=%v)", txn, drone, t.droneID, t.mixed)
	}
	missing := 0
	firstMissing := grid.Step{}
	for _, st := range path {
		o, ok := s.owners[cellSlot{int32(st.Cell), st.Slot}] // #nosec G115 -- cell IDs fit in INTEGER (config validated)
		if !ok || o.txn != idx {
			if missing == 0 {
				firstMissing = st
			}
			missing++
		}
	}
	if missing > 0 {
		s.add(KindFlightMismatch, "flight %s: %d of %d path steps not held by this txn (first: cell %d slot %d)",
			txn, missing, len(path), firstMissing.Cell, firstMissing.Slot)
	}
	if t.rows != len(path) {
		s.add(KindFlightMismatch, "flight %s: %d rows on the shards, path has %d steps", txn, t.rows, len(path))
	}
}

// scanDecisions checks the decision log against the rows: ABORTed txns have
// no rows, COMMITted txns have rows on exactly their participants.
func (s *state) scanDecisions(ctx context.Context, meta *pgxpool.Pool) error {
	rows, err := meta.Query(ctx, decisionsQuery)
	if err != nil {
		return err
	}
	defer rows.Close()
	var txn, decision string
	var participants []int32
	for rows.Next() {
		if err := rows.Scan(&txn, &decision, &participants); err != nil {
			return err
		}
		s.checkDecision(txn, decision, participants)
	}
	return rows.Err()
}

func (s *state) checkDecision(txn, decision string, participants []int32) {
	idx, hasRows := s.txnIndex[txn]
	switch decision {
	case "ABORT":
		s.counts.AbortedTxns++
		if hasRows {
			s.add(KindAbortedHasRows, "txn %s is ABORT in decision_log but has %d rows", txn, s.txns[idx].rows)
		}
	case "COMMIT":
		s.counts.CommitTxns++
		var want uint64
		for _, p := range participants {
			if p >= 0 && p < 64 {
				want |= 1 << uint(p)
			}
		}
		var got uint64
		if hasRows {
			s.txns[idx].committed = true
			got = s.txns[idx].shards
		}
		if got != want {
			s.add(KindPartialCommit, "txn %s is COMMIT on shards %v but has rows on shards %v", txn, participants, shardList(got))
		}
	}
}

// shardList expands a shard bit set.
func shardList(mask uint64) []int {
	var out []int
	for i := range 64 {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, i)
		}
	}
	return out
}
