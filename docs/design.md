# SkyGrid design decisions

These are the agreements every component must follow. Change them only by
team agreement, and update this file when you do.

## 1. Grid and IDs

- Grid: `width x height` cells (default 100 x 100).
- `cell_id = y * width + x`
- Regions: `region_cols x region_rows` blocks (default 5 x 4 = 20 regions,
  each 20 x 25 cells).
  - `region_w = width / region_cols`, `region_h = height / region_rows`
  - `region_id = (y / region_h) * region_cols + (x / region_w)` (integer division)
- Shards are 0-based: shard IDs are exactly `0 .. n-1`, where `n` is the
  number of shards in `config/skygrid.yaml` (the default config has four,
  `shard-0` ... `shard-3`).
- `region -> shard` comes **only** from `routing_table`; never hard-code it.

## 2. Path rule (deterministic)

- L-shaped path: move along x first, then along y, one cell per step.
- Both the start and end cells are included.
- Cell number `i` on the path (0-based) is reserved at slot `start_slot + i`.
- So `path_length = |dx| + |dy| + 1` and `end_slot = start_slot + path_length - 1`.

Everyone (coordinator, simulator, checker) must produce identical paths for the
same input. Keep this in one shared function with unit tests.

### Slot clock

- `slot = unix_ms / slot_duration_ms` (integer division), where `unix_ms` is
  wall-clock Unix time in milliseconds. With the default 1000 ms slots, slot
  `1795000000` starts at `unix_ms = 1795000000000`.
- Clients request slots in the future. The coordinator computes
  `current_slot` from its own clock and accepts a requested `start_slot` only
  inside the window

      current_slot - clock_skew_tolerance_slots <= start_slot <= current_slot + max_future_slots

  (`coordinator.clock_skew_tolerance_slots`, default 2;
  `coordinator.max_future_slots`, default 3600). A request outside the window
  is rejected with `400 INVALID`.
- If `unique_violation` retries (section 5) push `start_slot` past the upper
  bound, the request fails with `409 CONFLICT` and reason
  `start_slot window exhausted`.
- Every host's clock must be NTP-synced; skew between the simulator and the
  coordinator shows up directly as rejected or late requests.

## 3. Transaction IDs

- `txn_id = <coordinator_id>-<boot_unix_ms>-<counter>`,
  e.g. `coord-1-1795000000000-000123`.
  - `boot_unix_ms`: Unix time in milliseconds, captured once when the
    coordinator starts its ID generator.
  - `counter`: starts at 1 on every boot, zero-padded to at least 6 digits
    (it grows past 6 digits rather than wrapping).
  - Including the boot time means a restarted coordinator never reuses a
    `txn_id` from a previous run, so it cannot collide with old
    `decision_log` or `flights` rows.
  - `boot_unix_ms` and `counter` never contain `-`, so parse from the right;
    coordinator IDs may contain `-`.
- `coordinator_id` may contain only ASCII letters, digits, `-` and `_`, and is
  at most 150 characters, so the GID never needs escaping and always fits in
  Postgres's 199-byte GID limit:
  `8 ("skygrid:") + 150 + 1 + 19 (max int64) + 1 + 20 (max uint64) = 199`.
- Deployment rule: every running coordinator must have a unique
  `coordinator.id`, and a host's clock must not move backwards across a
  coordinator restart. `txn_id` uniqueness depends on both.
- `coordinator.id: auto` derives the ID from the host name (`c-<hostname>`,
  other characters replaced by `-`). Replicas of one ECS service share
  their environment, so the AWS deployment uses `auto`. Each Fargate task has
  its own host name.
- Postgres prepared-transaction GID: `skygrid:<txn_id>`.
  The recovery service only touches GIDs starting with `skygrid:`.

## 4. Reservation protocol

### Single-shard path
One ordinary transaction on that shard. No decision log entry.

### Flights are best-effort
The `flights` row is written to the metadata DB **after** the shard commit.
A failed write is logged and does not fail the request: the reservation rows
on the shards are the source of truth, and the `flights` table is history.

### Multi-shard path (2PC)
1. Sort participating shards by `shard_id` ascending (prevents lock-order deadlocks).
2. On each shard, in that order:
   `BEGIN; SET LOCAL lock_timeout = '<lock_timeout_ms>ms';`
   insert this shard's rows (sorted by `cell_id, time_slot`);
   `PREPARE TRANSACTION 'skygrid:<txn_id>';`
3. If any shard fails to prepare: `ROLLBACK PREPARED` on the ones that did
   prepare (no decision log entry is needed; see presumed abort below).
4. If all prepared: `INSERT INTO decision_log (... 'COMMIT' ...)`.
   - If that insert **conflicts** (recovery already logged ABORT), the
     coordinator must abort: `ROLLBACK PREPARED` everywhere.
5. `COMMIT PREPARED 'skygrid:<txn_id>'` on every shard.

Implementation notes (`internal/reserve/twophase.go`):
- If a prepare fails, `ROLLBACK PREPARED` is also sent to the failing shard,
  because its PREPARE may have happened before the error was seen; a GID
  that does not exist counts as rolled back.
- The decision insert and read run on a context detached from the request
  (2 s timeout), so a request timeout cannot hide whether the insert
  happened. If the insert fails, the coordinator reads the stored decision:
  COMMIT → commit, ABORT or none → roll back (presumed abort); if it cannot
  read it either, it leaves the prepared transactions to recovery and
  answers 503 `decision log unavailable`.
- Once COMMIT is logged the reservation is committed: `COMMIT PREPARED` is
  retried up to 5 times per shard and never rolled back; leftovers are
  finished by recovery.
- An attempt aborted at the decision step is retried on the same slot with a
  new `txn_id` (retry reason `lock_timeout`); if it was the last attempt the
  answer is 409 `transaction aborted (decision log)`.

### Presumed abort and the decision race
- No decision log entry means the transaction is treated as aborted.
- The recovery service, before rolling back a stale prepared transaction,
  first does `INSERT INTO decision_log (... 'ABORT', decided_by='recovery')
  ON CONFLICT DO NOTHING`, then re-reads the row and follows whatever decision
  is actually stored.
- Because `txn_id` is the primary key, the coordinator and recovery can never
  both "win".
- `cmd/recovery` scans every shard every `recovery.scan_interval_ms` for
  `skygrid:*` prepared transactions older than
  `recovery.prepared_age_threshold_ms`, groups them by GID (participants =
  the shards where the GID is prepared), claims ABORT, re-reads and applies
  the stored decision. It is idempotent and skips shards that are down.
  `recovery -once -min-age 0s` resolves everything immediately (used before
  the checker in experiment runs).
- Prepared-transaction GIDs are unique per Postgres cluster, not per
  database.

### Fault injection
`CRASH_AFTER=prepare|decision` (with optional `CRASH_PROBABILITY`, default
1.0) makes the coordinator exit with status 3 right after all shards
prepared or right after COMMIT was logged. `scripts/crash_test.sh` uses it
to check that recovery resolves the leftovers and the checker stays clean. This prevents a slow-but-alive coordinator from committing on one
  shard after recovery rolled back another.

## 5. Conflict and retry policy

| Postgres error | Meaning | Action |
|---|---|---|
| `lock_not_available` (55P03) | Cell held by an in-flight txn | Abort, back off, retry the **same** path |
| `unique_violation` (23505) | Cell already committed to another drone | Abort, retry with `start_slot + 1` (drone delays departure) |
| Shard unreachable or connection error | Failure | Abort, back off, retry the **same** path within the same `max_attempts` budget (retry reason `shard_error`) |

Backoff ("full jitter"): before attempt `n` (`n >= 2`), wait a uniformly
random duration in

    [0, min(backoff_max_ms, backoff_base_ms * 2^(n-2))]

milliseconds. With the defaults (`10`, `200`) the upper bound is 10 ms before
attempt 2, then 20, 40, 80, and 160 ms before attempt 6; it never exceeds
200 ms. There is no wait before the first attempt. `backoff_base_ms = 0`
turns backoff off (retries are immediate); experiment E1 uses it as the
"no backoff" policy.

Attempt budget: `coordinator.max_attempts` is the total number of attempts per
request, **including the first** (`max_attempts = 1` means no retries). The
`lock_not_available`, `unique_violation` and shard-error retries share this
single budget; each retry of any kind uses one attempt. Each attempt uses a
**new** `txn_id`. When the budget is exhausted, the **last** attempt decides
the answer: if it failed with a shard error, return 503; if it failed with a
conflict, return 409. Either way `attempts = max_attempts`.

The whole request, all attempts and backoffs included, is bounded by
`coordinator.request_timeout_ms` (default 5000, must exceed
`lock_timeout_ms`). Running out of time returns 503.

## 6. Safety invariants (checked by `cmd/checker/`)

1. No `(cell_id, time_slot)` appears on more than one shard (the PK already
   prevents duplicates within a shard).
2. Every reservation's `region_id` equals `RegionOfCell(cell_id)`.
3. Every row for a `txn_id` is either fully present on all its shards or absent
   everywhere (atomicity). Concretely, the rows for a flight equal exactly
   `Path(from, to, start_slot)`, and a `txn_id` whose decision is `ABORT` has
   no rows.
4. After recovery has run, no `skygrid:*` prepared transactions remain.

For cross-shard transactions the checker also verifies atomicity through the
decision log, independently of the best-effort `flights` rows: a `txn_id`
whose decision is `COMMIT` has rows on exactly the shards in
`decision_log.participants` (`partial_commit` otherwise), and a `txn_id`
with rows on two or more shards has a `COMMIT` decision
(`cross_shard_without_commit` otherwise).

Reservations without a `flights` row are a **warning**, not a violation,
because flights are written best-effort (section 4).

## 7. Metric names (fixed now so the dashboard works later)

| Metric | Type | Labels |
|---|---|---|
| `skygrid_reserve_requests_total` | counter | `result` = reserved / conflict / unavailable / invalid |
| `skygrid_reserve_latency_seconds` | histogram | `cross_shard` = true / false |
| `skygrid_2pc_total` | counter | `outcome` = commit / abort |
| `skygrid_retries_total` | counter | `reason` = lock_timeout / unique_violation / shard_error |
| `skygrid_recovery_actions_total` | counter | `action` = commit / rollback |
| `skygrid_shard_txns_total` | counter | `shard`, `kind` = single / 2pc (committed reservations per shard) |

The coordinator serves them on `GET /metrics`; the recovery service on
`-metrics-addr` (default `:9101`). A 2PC attempt whose decision is unknown
(decision log unreachable) counts as neither commit nor abort; retries
caused by an aborted decision count as `lock_timeout`. Prometheus and
Grafana run on the laptop (`make obs-up`, profile `obs`), with targets read
from `deploy/prometheus/targets/*.json`.

## 8. Placement strategies

- `scattered` (seeded default): `shard = region_id % shard_count`.
- `neighbor`: each shard owns one contiguous block of regions in row-major
  order, `shard = region_id * shard_count / region_count` (integer division).
  With 5 x 4 regions: 4 shards = one row each, 2 shards = top and bottom half,
  1 shard = everything.
- Switching placement = rewrite `routing_table` + bump `routing_version`
  (only on an empty system until live rebalancing exists). `cmd/seed`
  (`make seed-routing ARGS="-shards N -placement scattered|neighbor"`) does
  both in one transaction and refuses while reservations exist unless
  `-force` is given.
- Coordinators cache the table (`internal/router.TableRouter`), check
  `routing_version` every `coordinator.routing_refresh_ms`, and reload the
  whole table when it changes. A region with status `MIGRATING` is answered
  with `503 region <N> is migrating`.

## 9. Deployment and operations (AWS)

- ECS Fargate, ARM64, one region (us-east-1). The metadata DB and each shard
  are a Postgres 16 task with ephemeral storage. Coordinators sit behind an
  ALB; recovery and an `ops` service run alongside (`infra/README.md`).
- There is no service discovery in the lab account. `infra/scripts/deploy.sh`
  starts the database tasks first and writes their private IPs into the
  coordinator, recovery and ops task definitions (`SKYGRID_METADATA_DSN`,
  `SKYGRID_SHARD_<i>_DSN`). A replaced database task gets a new IP, which
  needs a redeploy.
- `cmd/ops` applies the embedded migrations, resets the data between runs
  (it rolls back leftover `skygrid:` prepared transactions, then truncates),
  rewrites the routing table and runs the checker. On AWS it is an HTTP
  service reachable only from the operator's IP.
- Prometheus and Grafana run on the laptop and scrape the tasks' public IPs
  (`targets.sh` writes the `file_sd` file).

## Known limitations

- `migrations/metadata/002_seed_routing.sql` seeds 20 regions with
  `region_id % 4`; run `cmd/seed` to use another shard count or placement.
  The shard count used is chosen by the seed (1 to the number of shards in
  `config/skygrid.yaml`); unused shards stay empty.
