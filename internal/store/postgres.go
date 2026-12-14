package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/db"
)

// insertSQL inserts one attempt's rows in a single statement (one round trip).
// ORDER BY gives every transaction the same lock order, which avoids
// deadlocks between overlapping paths.
const insertSQL = `
INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id)
SELECT c, s, r, $4, $5
FROM unnest($1::int[], $2::bigint[], $3::int[]) AS t(c, s, r)
ORDER BY c, s`

// setLockTimeoutSQL is the parameterized form of SET LOCAL lock_timeout
// (SET cannot take a $ parameter). The third argument "true" makes it local
// to the current transaction.
const setLockTimeoutSQL = `SELECT set_config('lock_timeout', $1, true)`

// errNotConnected is wrapped in a ShardError when a shard was unreachable at
// startup and therefore has no pool.
var errNotConnected = errors.New("not connected (unreachable at startup)")

// Postgres is the Store backed by one pgx pool per shard.
type Postgres struct {
	pools map[int]*pgxpool.Pool // shard ID -> pool; nil if unreachable at startup
}

// NewPostgres opens one pool per configured shard. It fails only if no shard
// is reachable; an unreachable shard is logged as a warning and every call on
// it returns a ShardError (the routing seed decides which shards are used).
func NewPostgres(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Postgres, error) {
	size := cfg.Coordinator.PoolSizePerShard
	if size <= 0 || size > math.MaxInt32 {
		return nil, fmt.Errorf("store: invalid pool_size_per_shard %d", size)
	}
	p := &Postgres{pools: make(map[int]*pgxpool.Pool, len(cfg.Shards))}
	for _, sh := range cfg.Shards {
		pool, err := db.NewPool(ctx, sh.DSN, int32(size)) // #nosec G115 -- range checked above
		if err != nil {
			log.Warn("shard unreachable at startup", slog.Int("shard", sh.ID), slog.Any("error", err))
			p.pools[sh.ID] = nil
			continue
		}
		p.pools[sh.ID] = pool
	}
	for _, pool := range p.pools {
		if pool != nil {
			return p, nil
		}
	}
	return nil, errors.New("store: no shard is reachable")
}

// Reserve implements Store: BEGIN; set lock_timeout; INSERT all rows; COMMIT.
// Any error rolls the transaction back.
func (p *Postgres) Reserve(ctx context.Context, shardID int, req Request) error {
	pool, err := p.pool(shardID)
	if err != nil {
		return err
	}
	return classify(ctx, shardID, reserveTx(ctx, pool, req))
}

// columns turns req into the three insert arrays, checking INTEGER ranges.
func columns(req Request) (cells []int32, slots []int64, regions []int32, err error) {
	cells = make([]int32, len(req.Rows))
	slots = make([]int64, len(req.Rows))
	regions = make([]int32, len(req.Rows))
	for i, r := range req.Rows {
		if r.CellID < 0 || r.CellID > math.MaxInt32 || r.RegionID < 0 || r.RegionID > math.MaxInt32 {
			return nil, nil, nil, fmt.Errorf("row %d: cell %d / region %d out of INTEGER range", i, r.CellID, r.RegionID)
		}
		cells[i] = int32(r.CellID)     // #nosec G115 -- range checked above
		regions[i] = int32(r.RegionID) // #nosec G115 -- range checked above
		slots[i] = r.TimeSlot
	}
	if req.DroneID < 0 || req.DroneID > math.MaxInt32 {
		return nil, nil, nil, fmt.Errorf("drone_id %d out of INTEGER range", req.DroneID)
	}
	return cells, slots, regions, nil
}

func reserveTx(ctx context.Context, pool *pgxpool.Pool, req Request) (err error) {
	cells, slots, regions, err := columns(req)
	if err != nil {
		return err
	}
	lockTimeout := strconv.FormatInt(req.LockTimeout.Milliseconds(), 10) + "ms"

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			// Rollback errors are ignored: the original error matters more,
			// and a broken connection is discarded by the pool anyway.
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	if _, err = tx.Exec(ctx, setLockTimeoutSQL, lockTimeout); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, insertSQL, cells, slots, regions, int32(req.DroneID), req.TxnID); err != nil { // #nosec G115 -- range checked above
		return err
	}
	return tx.Commit(ctx)
}

// Close closes every pool.
func (p *Postgres) Close() {
	for _, pool := range p.pools {
		if pool != nil {
			pool.Close()
		}
	}
}

// Compile-time check that Postgres implements Store.
var _ Store = (*Postgres)(nil)
