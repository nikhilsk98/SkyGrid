package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
)

// Postgres SQLSTATE codes the store cares about.
const (
	codeUniqueViolation  = "23505" // unique_violation
	codeLockNotAvailable = "55P03" // lock_not_available (lock_timeout fired)
	codeDeadlock         = "40P01" // deadlock_detected
)

// takenDetail matches the detail of a unique_violation on the reservations
// primary key, e.g.
//
//	Key (cell_id, time_slot)=(4580, 1795000216) already exists.
var takenDetail = regexp.MustCompile(`\(cell_id, time_slot\)=\((-?\d+), (-?\d+)\)`)

// classify turns an error from a reservation transaction into one of the
// typed errors documented on Store.Reserve. ctx is the caller's context: if
// it has ended, its error wins, because pgx reports a canceled query in
// several different ways.
func classify(ctx context.Context, shardID int, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case codeLockNotAvailable, codeDeadlock:
			return fmt.Errorf("shard %d: %w (sqlstate %s)", shardID, ErrLockTimeout, pgErr.Code)
		case codeUniqueViolation:
			return parseTaken(pgErr.Detail)
		}
	}
	return &ShardError{ShardID: shardID, Err: err}
}

// parseTaken builds a TakenError from a unique_violation detail. Parsing is
// cosmetic: on failure the cell and slot stay zero.
func parseTaken(detail string) *TakenError {
	m := takenDetail.FindStringSubmatch(detail)
	if m == nil {
		return &TakenError{}
	}
	cell, err1 := strconv.Atoi(m[1])
	slot, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return &TakenError{}
	}
	return &TakenError{CellID: cell, TimeSlot: slot}
}
