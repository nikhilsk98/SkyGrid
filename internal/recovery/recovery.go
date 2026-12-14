// Package recovery resolves stale SkyGrid prepared transactions left behind
// by a coordinator that crashed or lost contact in the middle of two-phase
// commit (docs/design.md section 4, "Presumed abort and the decision race").
//
// For every skygrid:* prepared transaction older than the age threshold it
// first claims the decision with INSERT ... 'ABORT' ON CONFLICT DO NOTHING,
// then re-reads the stored decision and follows it: COMMIT PREPARED if the
// coordinator had logged COMMIT, ROLLBACK PREPARED otherwise. Because txn_id
// is the decision_log primary key, recovery and a slow coordinator can never
// both win.
package recovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// Store is the shard access recovery needs. *store.Postgres implements it.
type Store interface {
	ShardIDs() []int
	PreparedGIDs(ctx context.Context, shardID int, minAgeMS int64) ([]string, error)
	CommitPrepared(ctx context.Context, shardID int, gid string) error
	RollbackPrepared(ctx context.Context, shardID int, gid string) error
}

// Decisions is the decision log. *metadata.Client implements it.
type Decisions interface {
	InsertDecision(ctx context.Context, txnID, decision string, participants []int, decidedBy string) (bool, error)
	GetDecision(ctx context.Context, txnID string) (string, bool, error)
}

// Action is one resolved prepared transaction on one shard.
type Action struct {
	GID      string
	Shard    int
	Decision string // metadata.DecisionCommit or DecisionAbort
	Claimed  bool   // recovery inserted the ABORT itself
	Err      error
}

// Stats summarizes one scan.
type Stats struct {
	Found      int // prepared transactions seen (gid, shard pairs)
	Committed  int
	RolledBack int
	Errors     int
	ShardsDown []int
}

// Resolver scans shards and resolves stale prepared transactions.
type Resolver struct {
	Store     Store
	Decisions Decisions
	MinAge    time.Duration
	Log       *slog.Logger
	// OnAction, if set, is called for every action (for metrics).
	OnAction func(Action)
}

// ScanOnce resolves everything currently stale and returns what it did. A
// shard that cannot be read is skipped and listed in Stats.ShardsDown.
func (r *Resolver) ScanOnce(ctx context.Context) Stats {
	var st Stats
	// gid -> shards it is prepared on.
	where := map[string][]int{}
	ids := r.Store.ShardIDs()
	sort.Ints(ids)
	for _, sh := range ids {
		gids, err := r.Store.PreparedGIDs(ctx, sh, r.MinAge.Milliseconds())
		if err != nil {
			st.ShardsDown = append(st.ShardsDown, sh)
			r.Log.Warn("cannot scan shard", slog.Int("shard", sh), slog.Any("error", err))
			continue
		}
		for _, g := range gids {
			where[g] = append(where[g], sh)
			st.Found++
		}
	}
	gids := make([]string, 0, len(where))
	for g := range where {
		gids = append(gids, g)
	}
	sort.Strings(gids)
	for _, gid := range gids {
		for _, a := range r.resolve(ctx, gid, where[gid]) {
			switch {
			case a.Err != nil:
				st.Errors++
			case a.Decision == metadata.DecisionCommit:
				st.Committed++
			default:
				st.RolledBack++
			}
			if r.OnAction != nil {
				r.OnAction(a)
			}
		}
	}
	return st
}

// resolve claims or reads the decision for one GID and applies it on every
// shard where it is prepared.
func (r *Resolver) resolve(ctx context.Context, gid string, shards []int) []Action {
	fail := func(err error) []Action {
		out := make([]Action, len(shards))
		for i, sh := range shards {
			out[i] = Action{GID: gid, Shard: sh, Err: err}
		}
		r.Log.Warn("cannot resolve prepared transaction", slog.String("gid", gid), slog.Any("error", err))
		return out
	}
	txn, ok := txnid.ParseGID(gid)
	if !ok {
		return fail(fmt.Errorf("recovery: not a SkyGrid gid %q", gid))
	}
	claimed, err := r.Decisions.InsertDecision(ctx, txn, metadata.DecisionAbort, shards, metadata.DecidedByRecovery)
	if err != nil {
		return fail(err)
	}
	decision, found, err := r.Decisions.GetDecision(ctx, txn)
	if err != nil {
		return fail(err)
	}
	if !found {
		return fail(fmt.Errorf("recovery: decision for %s vanished", txn))
	}
	out := make([]Action, 0, len(shards))
	for _, sh := range shards {
		a := Action{GID: gid, Shard: sh, Decision: decision, Claimed: claimed}
		if decision == metadata.DecisionCommit {
			a.Err = r.Store.CommitPrepared(ctx, sh, gid)
			if errors.Is(a.Err, store.ErrNotPrepared) {
				a.Err = nil // the coordinator finished it meanwhile
			}
		} else {
			a.Err = r.Store.RollbackPrepared(ctx, sh, gid)
		}
		if a.Err != nil {
			r.Log.Warn("resolve failed", slog.String("gid", gid), slog.Int("shard", sh), slog.String("decision", decision), slog.Any("error", a.Err))
		} else {
			r.Log.Info("resolved prepared transaction", slog.String("gid", gid), slog.Int("shard", sh),
				slog.String("decision", decision), slog.Bool("claimed_abort", claimed))
		}
		out = append(out, a)
	}
	return out
}

// Run calls ScanOnce every interval until ctx ends.
func (r *Resolver) Run(ctx context.Context, interval time.Duration, onScan func(Stats)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		st := r.ScanOnce(ctx)
		if onScan != nil {
			onScan(st)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
