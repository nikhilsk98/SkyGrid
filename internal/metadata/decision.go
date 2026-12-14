package metadata

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Decisions stored in decision_log.
const (
	DecisionCommit = "COMMIT"
	DecisionAbort  = "ABORT"
)

// DecidedByRecovery is decision_log.decided_by for decisions logged by the
// recovery service.
const DecidedByRecovery = "recovery"

// InsertDecision logs decision for txnID unless a decision already exists
// (txn_id is the primary key). inserted is false when another party (the
// coordinator or recovery) decided first; call GetDecision to learn the
// stored decision.
func (c *Client) InsertDecision(ctx context.Context, txnID, decision string, participants []int, decidedBy string) (inserted bool, err error) {
	ps := make([]int32, len(participants))
	for i, p := range participants {
		ps[i] = int32(p) // #nosec G115 -- shard IDs are small
	}
	tag, err := c.pool.Exec(ctx, `
		INSERT INTO decision_log (txn_id, decision, participants, decided_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (txn_id) DO NOTHING`, txnID, decision, ps, decidedBy)
	if err != nil {
		return false, fmt.Errorf("metadata: insert decision %s: %w", txnID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetDecision returns the stored decision for txnID; found is false when
// there is none (presumed abort).
func (c *Client) GetDecision(ctx context.Context, txnID string) (decision string, found bool, err error) {
	err = c.pool.QueryRow(ctx, `SELECT decision FROM decision_log WHERE txn_id = $1`, txnID).Scan(&decision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("metadata: get decision %s: %w", txnID, err)
	}
	return decision, true, nil
}
