package reserve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
)

// nowSlot is the current slot of the fixed test clock (1 s slots).
const nowSlot = int64(1795000000)

var fixedClock = func() time.Time { return time.UnixMilli(nowSlot * 1000) }

// fakeStore returns scripted errors, one per call, and records every call.
type fakeStore struct {
	mu      sync.Mutex
	script  []error // error for call i; nil (or past the end) means success
	calls   []store.Request
	shards  []int
	blockOn int // if > 0, call number blockOn waits for ctx to end

	prepareScript  []error
	prepares       int
	commitFailures int
	events         []string
}

func (f *fakeStore) Reserve(ctx context.Context, shardID int, req store.Request) error {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.shards = append(f.shards, shardID)
	n := len(f.calls)
	f.mu.Unlock()
	if n == f.blockOn {
		<-ctx.Done()
		return ctx.Err()
	}
	if n-1 < len(f.script) {
		return f.script[n-1]
	}
	return nil
}

// 2PC: prepareScript[i] is the error for Prepare call i; events records
// every protocol step as "prepare:<shard>", "commit:<shard>", "rollback:<shard>".
func (f *fakeStore) Prepare(ctx context.Context, shardID int, _ string, req store.Request) error {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.shards = append(f.shards, shardID)
	f.events = append(f.events, fmt.Sprintf("prepare:%d", shardID))
	i := f.prepares
	f.prepares++
	f.mu.Unlock()
	if i < len(f.prepareScript) {
		return f.prepareScript[i]
	}
	return ctx.Err()
}

func (f *fakeStore) CommitPrepared(_ context.Context, shardID int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, fmt.Sprintf("commit:%d", shardID))
	if f.commitFailures > 0 {
		f.commitFailures--
		return &store.ShardError{ShardID: shardID, Err: errors.New("blip")}
	}
	return nil
}

func (f *fakeStore) RollbackPrepared(_ context.Context, shardID int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, fmt.Sprintf("rollback:%d", shardID))
	return nil
}

func (f *fakeStore) Close() {}

// fakeDecisions is an in-memory decision log.
type fakeDecisions struct {
	mu        sync.Mutex
	stored    map[string]string
	preset    string // if set, a decision "recovery" logged before the coordinator
	insertErr error
	getErr    error
}

func (f *fakeDecisions) InsertDecision(_ context.Context, txn, d string, _ []int, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stored == nil {
		f.stored = map[string]string{}
	}
	if f.preset != "" {
		f.stored[txn] = f.preset
	}
	if f.insertErr != nil {
		return false, f.insertErr
	}
	if _, ok := f.stored[txn]; ok {
		return false, nil
	}
	f.stored[txn] = d
	return true, nil
}

func (f *fakeDecisions) GetDecision(_ context.Context, txn string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", false, f.getErr
	}
	d, ok := f.stored[txn]
	return d, ok, nil
}

// fakeFlights records flights and optionally fails.
type fakeFlights struct {
	mu      sync.Mutex
	flights []metadata.Flight
	err     error
}

func (f *fakeFlights) RecordFlight(_ context.Context, fl metadata.Flight) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flights = append(f.flights, fl)
	return f.err
}

// seqIDs hands out t-1, t-2, ...
type seqIDs struct{ n int }

func (s *seqIDs) Next() string { s.n++; return fmt.Sprintf("t-%d", s.n) }

// splitRouter puts regions 0..9 on shard 0 and the rest on shard 1.
type splitRouter struct{}

func (splitRouter) ShardFor(_ context.Context, region int) (int, error) { return region / 10, nil }

type testEnv struct {
	svc       *Service
	store     *fakeStore
	flights   *fakeFlights
	decisions *fakeDecisions
}

func newEnv(t *testing.T, script ...error) *testEnv {
	t.Helper()
	g, err := grid.New(100, 100, 5, 4)
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{store: &fakeStore{script: script}, flights: &fakeFlights{}, decisions: &fakeDecisions{}}
	env.svc, err = New(Deps{
		Grid:          g,
		Router:        router.SingleShardRouter{},
		Store:         env.store,
		Flights:       env.flights,
		IDs:           &seqIDs{},
		Clock:         fixedClock,
		RandN:         func(int64) int64 { return 0 }, // no real sleeping
		Log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Decisions:     env.decisions,
		CoordinatorID: "coord-test",
		Settings: Settings{
			MaxAttempts:             5,
			LockTimeout:             100 * time.Millisecond,
			BackoffBase:             10 * time.Millisecond,
			BackoffMax:              200 * time.Millisecond,
			RequestTimeout:          5 * time.Second,
			SlotDuration:            time.Second,
			MaxFutureSlots:          3600,
			ClockSkewToleranceSlots: 2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// apiRequest is the request from docs/api.md.
func apiRequest() Request {
	return Request{DroneID: 57, From: grid.Point{X: 3, Y: 10}, To: grid.Point{X: 80, Y: 62}, StartSlot: nowSlot + 100}
}

func taken(cell int, slot int64) error { return &store.TakenError{CellID: cell, TimeSlot: slot} }

var (
	errLock   = fmt.Errorf("shard 0: %w", store.ErrLockTimeout)
	shardDown = &store.ShardError{ShardID: 0, Err: errors.New("connection refused")}
)

func TestFirstAttemptSucceeds(t *testing.T) {
	env := newEnv(t)
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 1 || res.StartSlot != nowSlot+100 {
		t.Fatalf("got %+v", res)
	}
	if res.PathLength != 130 || res.EndSlot != nowSlot+100+129 {
		t.Errorf("path length %d, end slot %d", res.PathLength, res.EndSlot)
	}
	if len(res.Shards) != 1 || res.Shards[0] != 0 || res.CrossShard {
		t.Errorf("shards %v, cross %v", res.Shards, res.CrossShard)
	}
	if len(env.store.calls) != 1 || len(env.store.calls[0].Rows) != 130 {
		t.Fatalf("store calls %+v", env.store.calls)
	}
	call := env.store.calls[0]
	if call.TxnID != res.TxnID || call.DroneID != 57 || call.LockTimeout != 100*time.Millisecond {
		t.Errorf("store request %+v", call)
	}
	// Rows carry the right region: first cell (3,10) is region 0, last (80,62) is region 14.
	if call.Rows[0].RegionID != 0 || call.Rows[129].RegionID != 14 {
		t.Errorf("regions %d, %d", call.Rows[0].RegionID, call.Rows[129].RegionID)
	}
	if len(env.flights.flights) != 1 {
		t.Fatalf("flights %+v", env.flights.flights)
	}
	fl := env.flights.flights[0]
	want := metadata.Flight{TxnID: res.TxnID, DroneID: 57, FromCell: 1003, ToCell: 6280,
		StartSlot: res.StartSlot, EndSlot: res.EndSlot, CrossShard: false}
	if fl != want {
		t.Errorf("flight %+v, want %+v", fl, want)
	}
}

func TestLockTimeoutThenSuccess(t *testing.T) {
	env := newEnv(t, errLock)
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 2 || res.StartSlot != nowSlot+100 {
		t.Fatalf("got %+v", res)
	}
	if env.store.calls[0].Rows[0].TimeSlot != env.store.calls[1].Rows[0].TimeSlot {
		t.Error("lock timeout retry changed the slot")
	}
}

func TestTakenTwiceThenSuccess(t *testing.T) {
	// Matches the 200 example in docs/api.md: start_slot +2, attempts 3.
	env := newEnv(t, taken(4580, nowSlot+212), taken(4580, nowSlot+213))
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 3 || res.StartSlot != nowSlot+102 {
		t.Fatalf("got %+v", res)
	}
	if res.EndSlot != nowSlot+231 {
		t.Errorf("end slot %d", res.EndSlot)
	}
}

func TestTakenEveryAttempt(t *testing.T) {
	env := newEnv(t, taken(1, 1), taken(1, 2), taken(1, 3), taken(1, 4), taken(4580, nowSlot+216))
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Conflict || res.Attempts != 5 {
		t.Fatalf("got %+v", res)
	}
	if res.Reason != fmt.Sprintf("cell 4580 slot %d already reserved", nowSlot+216) {
		t.Errorf("reason %q", res.Reason)
	}
	if res.StartSlot != nowSlot+104 || res.TxnID != "t-5" {
		t.Errorf("last attempt slot %d txn %s", res.StartSlot, res.TxnID)
	}
}

func TestLockTimeoutEveryAttempt(t *testing.T) {
	env := newEnv(t, errLock, errLock, errLock, errLock, errLock)
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Conflict || res.Attempts != 5 || res.Reason != "lock timeout on shard 0" {
		t.Fatalf("got %+v", res)
	}
}

func TestShardErrorEveryAttempt(t *testing.T) {
	env := newEnv(t, shardDown, shardDown, shardDown, shardDown, shardDown)
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Attempts != 5 || res.Reason != "shard 0 unreachable" {
		t.Fatalf("got %+v", res)
	}
	if len(env.flights.flights) != 0 {
		t.Error("flight recorded for a failed request")
	}
}

func TestLastFailureDecides(t *testing.T) {
	env := newEnv(t, shardDown, shardDown, shardDown, shardDown, taken(7, 8))
	if res := env.svc.Reserve(context.Background(), apiRequest()); res.Outcome != Conflict {
		t.Errorf("shard errors then taken: got %+v, want Conflict", res)
	}
	env = newEnv(t, taken(7, 8), taken(7, 9), taken(7, 10), taken(7, 11), shardDown)
	if res := env.svc.Reserve(context.Background(), apiRequest()); res.Outcome != Unavailable {
		t.Errorf("taken then shard error: got %+v, want Unavailable", res)
	}
}

func TestWindowExhaustedMidRetry(t *testing.T) {
	env := newEnv(t, taken(1, 1), taken(1, 2), taken(1, 3))
	req := apiRequest()
	req.StartSlot = nowSlot + 3599 // two delays push it to +3601, past the window
	res := env.svc.Reserve(context.Background(), req)
	if res.Outcome != Conflict || res.Reason != "start_slot window exhausted" {
		t.Fatalf("got %+v", res)
	}
	if res.Attempts != 2 || len(env.store.calls) != 2 {
		t.Errorf("attempts %d, store calls %d; want 2", res.Attempts, len(env.store.calls))
	}
}

func TestInvalidInputs(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Request)
		reason string
	}{
		{"past", func(r *Request) { r.StartSlot = nowSlot - 10 }, fmt.Sprintf("start_slot %d is in the past (current slot %d)", nowSlot-10, nowSlot)},
		{"future", func(r *Request) { r.StartSlot = nowSlot + 3601 }, fmt.Sprintf("start_slot %d is more than 3600 slots ahead (current slot %d)", nowSlot+3601, nowSlot)},
		{"to.x high", func(r *Request) { r.To.X = 100 }, "to.x out of range"},
		{"to.y negative", func(r *Request) { r.To.Y = -1 }, "to.y out of range"},
		{"from.x negative", func(r *Request) { r.From.X = -1 }, "from.x out of range"},
		{"from.y high", func(r *Request) { r.From.Y = 100 }, "from.y out of range"},
		{"negative drone", func(r *Request) { r.DroneID = -1 }, "drone_id"},
		{"huge drone", func(r *Request) { r.DroneID = 1 << 31 }, "drone_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newEnv(t)
			req := apiRequest()
			tt.mutate(&req)
			res := env.svc.Reserve(context.Background(), req)
			if res.Outcome != Invalid || !strings.Contains(res.Reason, tt.reason) {
				t.Errorf("got %+v, want Invalid containing %q", res, tt.reason)
			}
			if len(env.store.calls) != 0 {
				t.Error("store called for an invalid request")
			}
		})
	}
}

func TestStartSlotWindowEdgesAccepted(t *testing.T) {
	for _, s := range []int64{nowSlot - 2, nowSlot, nowSlot + 3600} {
		env := newEnv(t)
		req := apiRequest()
		req.StartSlot = s
		if res := env.svc.Reserve(context.Background(), req); res.Outcome != Reserved {
			t.Errorf("start_slot %d: got %+v", s, res)
		}
	}
}

func TestRecordFlightFailureStillReserved(t *testing.T) {
	env := newEnv(t)
	env.flights.err = errors.New("metadata down")
	if res := env.svc.Reserve(context.Background(), apiRequest()); res.Outcome != Reserved {
		t.Errorf("got %+v, want Reserved", res)
	}
}

func TestDistinctTxnIDPerAttempt(t *testing.T) {
	env := newEnv(t, errLock, taken(1, 1), shardDown)
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Reserved || res.Attempts != 4 {
		t.Fatalf("got %+v", res)
	}
	seen := map[string]bool{}
	for _, c := range env.store.calls {
		if seen[c.TxnID] {
			t.Errorf("txn id %s reused", c.TxnID)
		}
		seen[c.TxnID] = true
	}
	if res.TxnID != env.store.calls[3].TxnID {
		t.Errorf("result txn %s is not the last attempt's", res.TxnID)
	}
}

func TestRequestTimeout(t *testing.T) {
	env := newEnv(t)
	env.svc.d.Settings.RequestTimeout = 20 * time.Millisecond
	env.store.blockOn = 1
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Reason != "request timed out" {
		t.Fatalf("got %+v", res)
	}
}

func TestNewRequiresDeps(t *testing.T) {
	if _, err := New(Deps{}); err == nil {
		t.Error("New with no deps succeeded")
	}
}

// migratingRouter reports region 0 as migrating.
type migratingRouter struct{}

func (migratingRouter) ShardFor(_ context.Context, region int) (int, error) {
	if region == 0 {
		return 0, &router.MigratingError{Region: 0}
	}
	return 0, nil
}

func TestMigratingRegionIsUnavailable(t *testing.T) {
	env := newEnv(t)
	env.svc.d.Router = migratingRouter{}
	res := env.svc.Reserve(context.Background(), apiRequest())
	if res.Outcome != Unavailable || res.Reason != "region 0 is migrating" {
		t.Fatalf("got %+v", res)
	}
	if len(env.store.calls) != 0 {
		t.Errorf("store called %d times", len(env.store.calls))
	}
}
