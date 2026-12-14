// Package reserve implements the coordinator's reservation algorithm:
// validate the request, compute the path, group it by shard, and try to
// reserve it with the conflict, retry and backoff policy from
// docs/design.md section 5.
//
// It knows nothing about HTTP or SQL: those live in internal/httpapi and
// internal/store.
package reserve

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/metrics"
	"github.com/nikhilsk98/SkyGrid/internal/retry"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
)

// flightRecordTimeout bounds the best-effort flights insert after a commit.
const flightRecordTimeout = time.Second

// Request is one reservation request, already decoded from JSON.
type Request struct {
	DroneID   int
	From, To  grid.Point
	StartSlot int64
}

// Outcome is the final answer to a request.
type Outcome int

// The possible outcomes. They map to HTTP 200, 409, 503 and 400.
const (
	Reserved Outcome = iota
	Conflict
	Unavailable
	Invalid
)

func (o Outcome) String() string {
	switch o {
	case Reserved:
		return "reserved"
	case Conflict:
		return "conflict"
	case Unavailable:
		return "unavailable"
	case Invalid:
		return "invalid"
	}
	return fmt.Sprintf("outcome(%d)", int(o))
}

// Result is everything the HTTP layer needs to build a response.
type Result struct {
	Outcome    Outcome
	TxnID      string // the last attempt's txn ID (empty for Invalid)
	StartSlot  int64  // the slot the last attempt started at
	EndSlot    int64
	PathLength int
	Shards     []int // sorted ascending
	CrossShard bool
	Attempts   int
	Reason     string // for Conflict, Unavailable, Invalid
}

// FlightRecorder writes the best-effort flights history row.
// *metadata.Client implements it.
type FlightRecorder interface {
	RecordFlight(ctx context.Context, f metadata.Flight) error
}

// IDGenerator hands out a new txn ID on every call. *txnid.Generator
// implements it.
type IDGenerator interface {
	Next() string
}

// Settings are the coordinator settings the algorithm needs.
type Settings struct {
	MaxAttempts             int
	LockTimeout             time.Duration
	BackoffBase             time.Duration
	BackoffMax              time.Duration
	RequestTimeout          time.Duration
	SlotDuration            time.Duration
	MaxFutureSlots          int64
	ClockSkewToleranceSlots int64
}

// Deps are the Service's collaborators. Every field is required.
type Deps struct {
	Grid     *grid.Grid
	Router   router.Router
	Store    store.Store
	Flights  FlightRecorder
	IDs      IDGenerator
	Clock    func() time.Time
	RandN    func(int64) int64 // like math/rand/v2.Int64N
	Log      *slog.Logger
	Settings Settings

	// Decisions is the 2PC decision log; required.
	Decisions DecisionLog
	// CoordinatorID is written to decision_log.decided_by.
	CoordinatorID string
	// Hooks are optional fault-injection callbacks.
	Hooks Hooks
	// Metrics is optional (nil = no metrics).
	Metrics *metrics.Metrics
}

// Service runs reservations. It is safe for concurrent use if its
// dependencies are.
type Service struct {
	d Deps
}

// New checks that every dependency is set and returns a Service.
func New(d Deps) (*Service, error) {
	switch {
	case d.Grid == nil, d.Router == nil, d.Store == nil, d.Flights == nil,
		d.IDs == nil, d.Clock == nil, d.RandN == nil, d.Log == nil, d.Decisions == nil:
		return nil, errors.New("reserve: every dependency must be set")
	case d.Settings.MaxAttempts < 1:
		return nil, errors.New("reserve: MaxAttempts must be at least 1")
	case d.Settings.RequestTimeout <= 0 || d.Settings.SlotDuration <= 0:
		return nil, errors.New("reserve: RequestTimeout and SlotDuration must be positive")
	}
	return &Service{d: d}, nil
}

// failure kinds remembered between attempts; the last one decides the answer
// when the attempt budget runs out.
type failureKind int

const (
	failNone failureKind = iota
	failLockTimeout
	failTaken
	failShard
	failAborted // recovery logged ABORT first
	failMeta    // decision log unreachable
)

// lastFailure describes the most recent failed attempt.
type lastFailure struct {
	kind  failureKind
	shard int
	taken *store.TakenError
}

// Reserve runs the whole algorithm for one request and always returns a
// Result; it never panics on bad input.
func (s *Service) Reserve(ctx context.Context, req Request) Result {
	start := time.Now()
	res := s.reserve(ctx, req)
	s.d.Metrics.Request(res.Outcome.String(), res.CrossShard || len(res.Shards) > 1, time.Since(start))
	if res.Outcome == Reserved {
		kind := "single"
		if res.CrossShard {
			kind = "2pc"
		}
		for _, sh := range res.Shards {
			s.d.Metrics.ShardTxn(sh, kind)
		}
	}
	s.d.Log.Info("reserve",
		slog.Int("drone_id", req.DroneID),
		slog.String("outcome", res.Outcome.String()),
		slog.Int("attempts", res.Attempts),
		slog.String("txn_id", res.TxnID),
		slog.Int64("start_slot", res.StartSlot),
		slog.String("reason", res.Reason),
		slog.Float64("latency_ms", float64(time.Since(start).Microseconds())/1000),
	)
	return res
}

func (s *Service) reserve(ctx context.Context, req Request) Result {
	set := s.d.Settings

	// 1. Validate.
	if reason := s.validate(req); reason != "" {
		return Result{Outcome: Invalid, Reason: reason}
	}
	currentSlot, err := s.currentSlot()
	if err != nil {
		return Result{Outcome: Unavailable, Reason: "coordinator clock error"}
	}
	if req.StartSlot < currentSlot-set.ClockSkewToleranceSlots {
		return Result{Outcome: Invalid, Reason: fmt.Sprintf(
			"start_slot %d is in the past (current slot %d)", req.StartSlot, currentSlot)}
	}
	if req.StartSlot > currentSlot+set.MaxFutureSlots {
		return Result{Outcome: Invalid, Reason: fmt.Sprintf(
			"start_slot %d is more than %d slots ahead (current slot %d)", req.StartSlot, set.MaxFutureSlots, currentSlot)}
	}

	// 2. Bound the whole request, every attempt and backoff included.
	ctx, cancel := context.WithTimeout(ctx, set.RequestTimeout)
	defer cancel()

	// 3. Attempt loop.
	slot := req.StartSlot
	var last lastFailure
	var txn string
	var lastShards []int // shards of the last attempt, for the latency label
	for attempt := 1; attempt <= set.MaxAttempts; attempt++ {
		if attempt > 1 {
			wait := retry.Backoff(attempt, set.BackoffBase, set.BackoffMax, s.d.RandN)
			if err := retry.Sleep(ctx, wait); err != nil {
				return timedOut(txn, slot, attempt-1)
			}
		}
		if now, err := s.currentSlot(); err == nil && slot > now+set.MaxFutureSlots {
			return Result{Outcome: Conflict, TxnID: txn, StartSlot: slot, Attempts: attempt - 1,
				Reason: "start_slot window exhausted"}
		}

		txn = s.d.IDs.Next() // a new txn ID for every attempt

		plan, err := s.plan(ctx, req, slot)
		if err != nil {
			if errors.Is(err, grid.ErrInvalidSlot) || errors.Is(err, grid.ErrOutOfRange) {
				return Result{Outcome: Invalid, TxnID: txn, StartSlot: slot, Attempts: attempt, Reason: err.Error()}
			}
			var migrating *router.MigratingError
			if errors.As(err, &migrating) {
				return Result{Outcome: Unavailable, TxnID: txn, StartSlot: slot, Attempts: attempt, Reason: migrating.Error()}
			}
			return Result{Outcome: Unavailable, TxnID: txn, StartSlot: slot, Attempts: attempt,
				Reason: "routing unavailable: " + err.Error()}
		}
		shard := plan.shards[0]
		if len(plan.shards) == 1 {
			err = s.d.Store.Reserve(ctx, shard, store.Request{
				TxnID:       txn,
				DroneID:     req.DroneID,
				Rows:        plan.rows[shard],
				LockTimeout: set.LockTimeout,
			})
		} else {
			shard, err = s.twoPhase(ctx, txn, req.DroneID, plan)
		}

		var taken *store.TakenError
		var shardErr *store.ShardError
		switch {
		case err == nil:
			res := Result{
				Outcome:    Reserved,
				TxnID:      txn,
				StartSlot:  slot,
				EndSlot:    slot + int64(plan.pathLength) - 1,
				PathLength: plan.pathLength,
				Shards:     plan.shards,
				CrossShard: len(plan.shards) > 1,
				Attempts:   attempt,
			}
			s.recordFlight(ctx, req, res)
			return res
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return timedOut(txn, slot, attempt)
		case errors.Is(err, store.ErrLockTimeout):
			last = lastFailure{kind: failLockTimeout, shard: shard} // retry the same slot
		case errors.As(err, &taken):
			last = lastFailure{kind: failTaken, shard: shard, taken: taken}
			if attempt < set.MaxAttempts {
				slot++ // the drone delays departure by one slot
			}
		case errors.As(err, &shardErr):
			last = lastFailure{kind: failShard, shard: shardErr.ShardID} // retry the same slot
		case errors.Is(err, errAbortedByRecovery):
			last = lastFailure{kind: failAborted} // retry the same slot with a new txn
		case errors.As(err, new(*decisionLogError)):
			last = lastFailure{kind: failMeta}
		default:
			// The store promises typed errors; treat anything else as a shard error.
			last = lastFailure{kind: failShard, shard: shard}
		}
		if attempt < set.MaxAttempts {
			s.d.Metrics.Retry(last.retryReason())
		}
		lastShards = plan.shards
		s.d.Log.Debug("reserve attempt failed",
			slog.String("txn_id", txn), slog.Int("attempt", attempt),
			slog.String("reason", last.retryReason()), slog.Any("error", err))
	}

	// 4. Budget exhausted: the last failure decides.
	res := Result{TxnID: txn, StartSlot: slot, Attempts: set.MaxAttempts, Shards: lastShards}
	switch last.kind {
	case failShard:
		res.Outcome = Unavailable
		res.Reason = fmt.Sprintf("shard %d unreachable", last.shard)
	case failLockTimeout:
		res.Outcome = Conflict
		res.Reason = fmt.Sprintf("lock timeout on shard %d", last.shard)
	case failAborted:
		res.Outcome = Conflict
		res.Reason = "transaction aborted (decision log)"
	case failMeta:
		res.Outcome = Unavailable
		res.Reason = "decision log unavailable"
	default:
		res.Outcome = Conflict
		if last.taken != nil && (last.taken.CellID != 0 || last.taken.TimeSlot != 0) {
			res.Reason = fmt.Sprintf("cell %d slot %d already reserved", last.taken.CellID, last.taken.TimeSlot)
		} else {
			res.Reason = "a cell on the path is already reserved"
		}
	}
	return res
}

// retryReason is the metric label for a retry (docs/design.md section 7).
func (f lastFailure) retryReason() string {
	switch f.kind {
	case failLockTimeout, failAborted:
		return "lock_timeout"
	case failMeta:
		return "shard_error"
	case failTaken:
		return "unique_violation"
	case failShard:
		return "shard_error"
	}
	return ""
}

func timedOut(txn string, slot int64, attempts int) Result {
	return Result{Outcome: Unavailable, TxnID: txn, StartSlot: slot, Attempts: attempts, Reason: "request timed out"}
}

// validate returns a non-empty reason if the request is malformed.
func (s *Service) validate(req Request) string {
	if req.DroneID < 0 || req.DroneID > math.MaxInt32 {
		return "drone_id must be between 0 and 2147483647"
	}
	g := s.d.Grid
	checks := []struct {
		name  string
		v, hi int
	}{
		{"from.x", req.From.X, g.Width()},
		{"from.y", req.From.Y, g.Height()},
		{"to.x", req.To.X, g.Width()},
		{"to.y", req.To.Y, g.Height()},
	}
	for _, c := range checks {
		if c.v < 0 || c.v >= c.hi {
			return c.name + " out of range"
		}
	}
	return ""
}

func (s *Service) currentSlot() (int64, error) {
	return grid.SlotAt(s.d.Clock(), s.d.Settings.SlotDuration)
}

// plan is one attempt's path grouped by owning shard.
type plan struct {
	rows       map[int][]store.Row // shard ID -> rows
	shards     []int               // sorted ascending
	pathLength int
}

func (s *Service) plan(ctx context.Context, req Request, slot int64) (plan, error) {
	steps, err := s.d.Grid.Path(req.From, req.To, slot)
	if err != nil {
		return plan{}, err
	}
	p := plan{rows: make(map[int][]store.Row), pathLength: len(steps)}
	for _, st := range steps {
		region, err := s.d.Grid.RegionOfCell(st.Cell)
		if err != nil {
			return plan{}, err
		}
		shard, err := s.d.Router.ShardFor(ctx, int(region))
		if err != nil {
			return plan{}, fmt.Errorf("region %d: %w", region, err)
		}
		if _, seen := p.rows[shard]; !seen {
			p.shards = append(p.shards, shard)
		}
		p.rows[shard] = append(p.rows[shard], store.Row{CellID: int(st.Cell), TimeSlot: st.Slot, RegionID: int(region)})
	}
	sort.Ints(p.shards)
	return p, nil
}

// recordFlight writes the flights row best-effort. It uses its own short
// timeout on a context that is not canceled with the request, so a request
// that finished just in time still gets its history row.
func (s *Service) recordFlight(ctx context.Context, req Request, res Result) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flightRecordTimeout)
	defer cancel()
	from, _ := s.d.Grid.CellID(req.From) // validated earlier
	to, _ := s.d.Grid.CellID(req.To)
	err := s.d.Flights.RecordFlight(ctx, metadata.Flight{
		TxnID:      res.TxnID,
		DroneID:    req.DroneID,
		FromCell:   int(from),
		ToCell:     int(to),
		StartSlot:  res.StartSlot,
		EndSlot:    res.EndSlot,
		CrossShard: res.CrossShard,
	})
	if err != nil {
		s.d.Log.Warn("flights row not recorded (best-effort)", slog.String("txn_id", res.TxnID), slog.Any("error", err))
	}
}
