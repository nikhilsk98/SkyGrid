package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// codeUndefinedObject is what COMMIT/ROLLBACK PREPARED report for a GID that
// does not exist (already resolved, or never prepared).
const codeUndefinedObject = "42704"

// safeGID matches the GIDs SkyGrid generates. PREPARE TRANSACTION and
// COMMIT/ROLLBACK PREPARED cannot take bind parameters, so the GID is spliced
// into the statement and must be validated first.
var safeGID = regexp.MustCompile(`^skygrid:[A-Za-z0-9_:\-]{1,191}$`)

func checkGID(gid string) error {
	if !txnid.IsSkyGridGID(gid) || !safeGID.MatchString(gid) {
		return fmt.Errorf("store: refusing unsafe prepared-transaction gid %q", gid)
	}
	return nil
}

// Prepare runs phase one of two-phase commit on one shard: BEGIN, set the
// lock timeout, insert every row of req, PREPARE TRANSACTION gid. On success
// the rows are durable but invisible and keep their locks until
// CommitPrepared or RollbackPrepared.
//
// Errors are classified like Reserve's. If the connection broke after
// PREPARE was sent, the transaction may or may not be prepared; callers
// should call RollbackPrepared on this shard too when aborting (a missing
// GID counts as success there).
func (p *Postgres) Prepare(ctx context.Context, shardID int, gid string, req Request) error {
	if err := checkGID(gid); err != nil {
		return &ShardError{ShardID: shardID, Err: err}
	}
	pool, err := p.pool(shardID)
	if err != nil {
		return err
	}
	return classify(ctx, shardID, prepareTx(ctx, pool, gid, req))
}

func prepareTx(ctx context.Context, pool *pgxpool.Pool, gid string, req Request) (err error) {
	cells, slots, regions, err := columns(req)
	if err != nil {
		return err
	}
	// A dedicated connection: the transaction is bound to the session until
	// PREPARE TRANSACTION detaches it.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	if _, err = conn.Exec(ctx, "BEGIN"); err != nil {
		return err
	}
	prepared := false
	defer func() {
		if err != nil && !prepared {
			_, _ = conn.Exec(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()
	lockTimeout := strconv.FormatInt(req.LockTimeout.Milliseconds(), 10) + "ms"
	if _, err = conn.Exec(ctx, setLockTimeoutSQL, lockTimeout); err != nil {
		return err
	}
	if _, err = conn.Exec(ctx, insertSQL, cells, slots, regions, int32(req.DroneID), req.TxnID); err != nil { // #nosec G115 -- checked in columns
		return err
	}
	if _, err = conn.Exec(ctx, "PREPARE TRANSACTION '"+gid+"'"); err != nil {
		return err
	}
	prepared = true
	return nil
}

// CommitPrepared commits a prepared transaction. A GID that no longer exists
// is reported as ErrNotPrepared so the caller can tell it apart.
func (p *Postgres) CommitPrepared(ctx context.Context, shardID int, gid string) error {
	return p.finish(ctx, shardID, gid, "COMMIT PREPARED '", true)
}

// RollbackPrepared rolls back a prepared transaction. A GID that does not
// exist counts as success: it was never prepared or is already resolved.
func (p *Postgres) RollbackPrepared(ctx context.Context, shardID int, gid string) error {
	return p.finish(ctx, shardID, gid, "ROLLBACK PREPARED '", false)
}

// ErrNotPrepared means COMMIT PREPARED found no such prepared transaction.
var ErrNotPrepared = errors.New("store: no such prepared transaction")

func (p *Postgres) finish(ctx context.Context, shardID int, gid, stmt string, commit bool) error {
	if err := checkGID(gid); err != nil {
		return &ShardError{ShardID: shardID, Err: err}
	}
	pool, err := p.pool(shardID)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, stmt+gid+"'")
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == codeUndefinedObject {
		if commit {
			return fmt.Errorf("shard %d: %w", shardID, ErrNotPrepared)
		}
		return nil
	}
	return classify(ctx, shardID, err)
}

// PreparedGIDs lists SkyGrid prepared transactions on a shard that are older
// than minAgeMS milliseconds.
func (p *Postgres) PreparedGIDs(ctx context.Context, shardID int, minAgeMS int64) ([]string, error) {
	pool, err := p.pool(shardID)
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `
		SELECT gid FROM pg_prepared_xacts
		WHERE gid LIKE $1 AND database = current_database()
		  AND prepared < now() - make_interval(secs => $2::double precision / 1000)
		ORDER BY prepared`, txnid.GIDPrefix+"%", minAgeMS)
	if err != nil {
		return nil, classify(ctx, shardID, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, classify(ctx, shardID, err)
		}
		out = append(out, gid)
	}
	return out, classify(ctx, shardID, rows.Err())
}

// pool returns the pool for a shard or a ShardError.
func (p *Postgres) pool(shardID int) (*pgxpool.Pool, error) {
	pool, known := p.pools[shardID]
	if !known {
		return nil, &ShardError{ShardID: shardID, Err: errors.New("unknown shard")}
	}
	if pool == nil {
		return nil, &ShardError{ShardID: shardID, Err: errNotConnected}
	}
	return pool, nil
}

// ShardIDs returns every configured shard ID.
func (p *Postgres) ShardIDs() []int {
	ids := make([]int, 0, len(p.pools))
	for id := range p.pools {
		ids = append(ids, id)
	}
	return ids
}
