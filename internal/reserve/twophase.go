package reserve

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// DecisionLog is the 2PC decision log in the metadata DB. *metadata.Client
// implements it.
type DecisionLog interface {
	InsertDecision(ctx context.Context, txnID, decision string, participants []int, decidedBy string) (inserted bool, err error)
	GetDecision(ctx context.Context, txnID string) (decision string, found bool, err error)
}

// Hooks are optional callbacks at the two crash points of the protocol
// (used for fault injection, see CRASH_AFTER in cmd/coordinator).
type Hooks struct {
	AfterPrepare  func(txnID string) // every shard prepared, no decision yet
	AfterDecision func(txnID string) // COMMIT logged, nothing committed yet
}

const (
	// decisionTimeout bounds the decision-log insert and read. They run on
	// a context detached from the request so that a request timeout cannot
	// leave the coordinator unsure whether its own insert happened.
	decisionTimeout = 2 * time.Second
	// finishTimeout bounds each COMMIT/ROLLBACK PREPARED call.
	finishTimeout = 2 * time.Second
	// commitTries is how often COMMIT PREPARED is tried per shard before the
	// coordinator gives up and leaves the shard to the recovery service.
	commitTries = 5
)

// errAbortedByRecovery means recovery logged ABORT for this txn before the
// coordinator could log COMMIT, so the coordinator rolled back.
var errAbortedByRecovery = errors.New("reserve: transaction aborted (ABORT stored, or no decision could be logged)")

// decisionLogError means the decision log could not be written or read. If
// the outcome is unknown the prepared transactions are left for recovery.
type decisionLogError struct{ err error }

func (e *decisionLogError) Error() string { return "reserve: decision log: " + e.err.Error() }
func (e *decisionLogError) Unwrap() error { return e.err }

// twoPhase reserves a multi-shard plan with two-phase commit
// (docs/design.md section 4). On failure it returns the shard that failed
// (for 503 reasons) and an error classified like store.Reserve's, or
// errAbortedByRecovery, or *decisionLogError.
func (s *Service) twoPhase(ctx context.Context, txn string, droneID int, p plan) (shard int, err error) {
	gid := txnid.GID(txn)
	defer func() {
		var dl *decisionLogError
		switch {
		case err == nil:
			s.d.Metrics.TwoPC("commit")
		case !errors.As(err, &dl): // an unknown decision is neither
			s.d.Metrics.TwoPC("abort")
		}
	}()

	// Phase 1: prepare on every shard in ascending shard order.
	touched := make([]int, 0, len(p.shards))
	for _, sh := range p.shards {
		touched = append(touched, sh)
		err := s.d.Store.Prepare(ctx, sh, gid, store.Request{
			TxnID: txn, DroneID: droneID, Rows: p.rows[sh], LockTimeout: s.d.Settings.LockTimeout,
		})
		if err != nil {
			// The failing shard is included: its PREPARE may have happened
			// even though we saw an error.
			s.rollbackAll(ctx, gid, touched)
			return sh, err
		}
	}
	if h := s.d.Hooks.AfterPrepare; h != nil {
		h(txn)
	}
	if err := ctx.Err(); err != nil {
		s.rollbackAll(ctx, gid, touched)
		return 0, err
	}

	// Decision: whoever inserts first wins (txn_id is the primary key).
	decision, err := s.decide(ctx, txn, p.shards)
	if err != nil {
		return 0, err // outcome unknown: prepared txns left for recovery
	}
	if decision != metadata.DecisionCommit {
		s.rollbackAll(ctx, gid, p.shards)
		return 0, errAbortedByRecovery
	}
	if h := s.d.Hooks.AfterDecision; h != nil {
		h(txn)
	}

	// Phase 2: the decision is durable, so the reservation is committed
	// whatever happens next; finish on a detached context.
	s.commitAll(ctx, gid, p.shards)
	return 0, nil
}

// decide logs COMMIT and returns the decision actually stored.
func (s *Service) decide(ctx context.Context, txn string, shards []int) (string, error) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), decisionTimeout)
	defer cancel()
	inserted, insertErr := s.d.Decisions.InsertDecision(dctx, txn, metadata.DecisionCommit, shards, s.d.CoordinatorID)
	if insertErr == nil && inserted {
		return metadata.DecisionCommit, nil
	}
	// Either recovery decided first, or the insert failed and may or may
	// not have happened: read what is stored.
	d, found, err := s.d.Decisions.GetDecision(dctx, txn)
	switch {
	case err != nil:
		if insertErr == nil {
			insertErr = err
		}
		s.d.Log.Warn("2PC decision unknown; leaving prepared transactions to recovery",
			slog.String("txn_id", txn), slog.Any("error", insertErr))
		return "", &decisionLogError{err: insertErr}
	case found:
		return d, nil
	case insertErr != nil:
		// Nothing stored and the insert failed: presumed abort.
		return metadata.DecisionAbort, nil
	}
	// Not inserted but not found either should not happen; abort.
	return metadata.DecisionAbort, nil
}

// rollbackAll rolls back gid on every shard, best-effort; recovery cleans up
// anything that fails here.
func (s *Service) rollbackAll(ctx context.Context, gid string, shards []int) {
	for _, sh := range shards {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
		err := s.d.Store.RollbackPrepared(rctx, sh, gid)
		cancel()
		if err != nil {
			s.d.Log.Warn("rollback prepared failed; recovery will resolve it",
				slog.String("gid", gid), slog.Int("shard", sh), slog.Any("error", err))
		}
	}
}

// commitAll commits gid on every shard, retrying a few times per shard.
func (s *Service) commitAll(ctx context.Context, gid string, shards []int) {
	for _, sh := range shards {
		var err error
		for try := 1; try <= commitTries; try++ {
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
			err = s.d.Store.CommitPrepared(cctx, sh, gid)
			cancel()
			if err == nil || errors.Is(err, store.ErrNotPrepared) {
				// ErrNotPrepared: recovery already committed it (the
				// decision is COMMIT, so recovery can only commit).
				err = nil
				break
			}
			time.Sleep(time.Duration(try) * 20 * time.Millisecond)
		}
		if err != nil {
			s.d.Log.Error("commit prepared failed; recovery will finish it",
				slog.String("gid", gid), slog.Int("shard", sh), slog.Any("error", err))
		}
	}
}
