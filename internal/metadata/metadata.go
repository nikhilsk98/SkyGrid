// Package metadata talks to the shared metadata database (routing table,
// decision log, drones, flights). Phase 1 uses it for health checks and the
// best-effort flights history.
package metadata

import (
	"context"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/db"
)

// Flight is one row of the flights table: the history record of a
// successful reservation.
type Flight struct {
	TxnID      string
	DroneID    int
	FromCell   int
	ToCell     int
	StartSlot  int64
	EndSlot    int64
	CrossShard bool
}

// recordFlightSQL is idempotent: recording the same txn_id twice is a no-op.
const recordFlightSQL = `
INSERT INTO flights (txn_id, drone_id, from_cell, to_cell, start_slot, end_slot, cross_shard)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (txn_id) DO NOTHING`

// Client is a connection pool on the metadata DB.
type Client struct {
	pool *pgxpool.Pool
}

// New connects to the metadata DB at dsn with at most maxConns connections.
// It fails if the database does not answer.
func New(ctx context.Context, dsn string, maxConns int) (*Client, error) {
	if maxConns <= 0 || maxConns > math.MaxInt32 {
		return nil, fmt.Errorf("metadata: invalid pool size %d", maxConns)
	}
	pool, err := db.NewPool(ctx, dsn, int32(maxConns)) // #nosec G115 -- range checked above
	if err != nil {
		return nil, fmt.Errorf("metadata: %w", err)
	}
	return &Client{pool: pool}, nil
}

// Ping checks that the metadata DB answers.
func (c *Client) Ping(ctx context.Context) error {
	return c.pool.Ping(ctx)
}

// RecordFlight inserts f into flights. A row with the same txn_id is left
// unchanged.
func (c *Client) RecordFlight(ctx context.Context, f Flight) error {
	_, err := c.pool.Exec(ctx, recordFlightSQL,
		f.TxnID, f.DroneID, f.FromCell, f.ToCell, f.StartSlot, f.EndSlot, f.CrossShard)
	if err != nil {
		return fmt.Errorf("metadata: record flight %s: %w", f.TxnID, err)
	}
	return nil
}

// Close closes the pool.
func (c *Client) Close() {
	c.pool.Close()
}
