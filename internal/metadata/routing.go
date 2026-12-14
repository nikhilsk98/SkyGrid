package metadata

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Region statuses in routing_table.
const (
	StatusActive    = "ACTIVE"
	StatusMigrating = "MIGRATING"
)

// RegionRoute is one routing_table row.
type RegionRoute struct {
	RegionID int
	ShardID  int
	Status   string
}

// Routing is a consistent snapshot of routing_table and routing_version.
type Routing struct {
	Version   int64
	Placement string
	Regions   []RegionRoute // ordered by region_id
}

// RoutingVersion returns the current routing_version.version.
func (c *Client) RoutingVersion(ctx context.Context) (int64, error) {
	var v int64
	if err := c.pool.QueryRow(ctx, `SELECT version FROM routing_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("metadata: routing version: %w", err)
	}
	return v, nil
}

// LoadRouting reads routing_version and routing_table in one repeatable-read
// transaction, so the version always matches the rows.
func (c *Client) LoadRouting(ctx context.Context) (r Routing, err error) {
	tx, err := c.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Routing{}, fmt.Errorf("metadata: load routing: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := tx.QueryRow(ctx, `SELECT version, placement FROM routing_version`).Scan(&r.Version, &r.Placement); err != nil {
		return Routing{}, fmt.Errorf("metadata: load routing version: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT region_id, shard_id, status FROM routing_table ORDER BY region_id`)
	if err != nil {
		return Routing{}, fmt.Errorf("metadata: load routing table: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rr RegionRoute
		if err := rows.Scan(&rr.RegionID, &rr.ShardID, &rr.Status); err != nil {
			return Routing{}, err
		}
		r.Regions = append(r.Regions, rr)
	}
	if err := rows.Err(); err != nil {
		return Routing{}, err
	}
	return r, nil
}

// ErrNotEmpty is returned by WriteRouting when shards still hold reservations
// and force is false.
var ErrNotEmpty = errors.New("metadata: refusing to change placement while reservations exist")

// WriteRouting replaces routing_table with shardOf (index = region_id), all
// ACTIVE, and bumps routing_version, in one transaction. It returns the new
// version.
func (c *Client) WriteRouting(ctx context.Context, shardOf []int, placement string) (int64, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("metadata: write routing: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, `DELETE FROM routing_table`); err != nil {
		return 0, fmt.Errorf("metadata: clear routing table: %w", err)
	}
	regions := make([]int32, len(shardOf))
	shards := make([]int32, len(shardOf))
	for r, s := range shardOf {
		regions[r], shards[r] = int32(r), int32(s) // #nosec G115 -- small region and shard counts
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO routing_table (region_id, shard_id) SELECT * FROM unnest($1::int[], $2::int[])`,
		regions, shards); err != nil {
		return 0, fmt.Errorf("metadata: insert routing table: %w", err)
	}
	var v int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO routing_version (id, version, placement) VALUES (TRUE, 1, $1)
		ON CONFLICT (id) DO UPDATE SET version = routing_version.version + 1, placement = $1, updated_at = now()
		RETURNING version`, placement).Scan(&v); err != nil {
		return 0, fmt.Errorf("metadata: bump routing version: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("metadata: write routing: %w", err)
	}
	return v, nil
}
