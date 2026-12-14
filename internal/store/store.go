// Package store reserves (cell, slot) rows on the reservation shards.
//
// Phase 1 has one operation, Reserve, which runs one ordinary transaction on
// one shard. Phase 2 adds Prepare / CommitPrepared / RollbackPrepared for
// cross-shard two-phase commit (docs/design.md section 4).
package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Row is one (cell, slot) reservation on a shard.
type Row struct {
	CellID   int
	TimeSlot int64
	RegionID int
}

// Request is everything one shard needs to reserve one attempt's rows.
type Request struct {
	TxnID       string
	DroneID     int
	Rows        []Row // the caller does not need to sort; the store sorts
	LockTimeout time.Duration
}

// Store reserves rows on shards, in one transaction or with two-phase commit.
type Store interface {
	// Reserve inserts every row of req on shard shardID in one transaction:
	// either all rows are committed or none are.
	//
	// Errors (inspect them with errors.Is / errors.As):
	//   - ErrLockTimeout: a row is locked by another in-flight transaction.
	//   - *TakenError: a row is already committed by another transaction.
	//   - *ShardError: the shard is unknown, unreachable, or failed unexpectedly.
	//   - context.Canceled / context.DeadlineExceeded, returned unwrapped.
	Reserve(ctx context.Context, shardID int, req Request) error

	// Prepare is phase one of two-phase commit on one shard: insert req's
	// rows and PREPARE TRANSACTION gid. Errors are classified like Reserve's.
	Prepare(ctx context.Context, shardID int, gid string, req Request) error

	// CommitPrepared commits a prepared transaction. A GID that does not
	// exist returns an error wrapping ErrNotPrepared.
	CommitPrepared(ctx context.Context, shardID int, gid string) error

	// RollbackPrepared rolls back a prepared transaction; a GID that does
	// not exist counts as success.
	RollbackPrepared(ctx context.Context, shardID int, gid string) error

	// Close releases every connection.
	Close()
}

// ErrLockTimeout means a row was held by another in-flight transaction for
// longer than the lock timeout (SQLSTATE 55P03), or Postgres picked this
// transaction as a deadlock victim (40P01). Retrying the same rows may work.
var ErrLockTimeout = errors.New("store: lock timeout")

// TakenError means a (cell, slot) is already reserved by a committed
// transaction (SQLSTATE 23505). CellID and TimeSlot are parsed from the
// Postgres error detail; they are zero if parsing failed. They are only used
// to build a readable 409 reason.
type TakenError struct {
	CellID   int
	TimeSlot int64
}

func (e *TakenError) Error() string {
	if e.CellID == 0 && e.TimeSlot == 0 {
		return "store: cell already reserved"
	}
	return fmt.Sprintf("store: cell %d slot %d already reserved", e.CellID, e.TimeSlot)
}

// ShardError means the shard could not do the work: it is unknown, not
// connected, unreachable, or returned an unexpected database error.
type ShardError struct {
	ShardID int
	Err     error
}

func (e *ShardError) Error() string {
	return fmt.Sprintf("store: shard %d: %v", e.ShardID, e.Err)
}

func (e *ShardError) Unwrap() error { return e.Err }
