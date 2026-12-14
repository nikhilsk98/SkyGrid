# Lessons learned: notes (raw material, not a submission)

> These are **notes** for each team member's individual reflection. They
> collect concrete examples from the project per course concept. Rewrite them
> in your own words; do not submit this file as is.

## Partitioning
- 20 logical regions mapped to N shards through a versioned routing table (`internal/router`, `internal/placement`). Shard count and placement change without touching the grid or the data model.
- Placement decides how often a path crosses shards. With 4 shards, 31 adjacent region pairs cross shards under `scattered` against 15 under `neighbor` (seed tool output). E3 measures what that does to the 2PC share and latency.
- Hot spots defeat partitioning: under E1's hot spot, 80% of destinations fall in one region, so one shard takes most of the writes whatever the shard count.

## Distributed transactions and 2PC blocking
- Cross-shard paths use Postgres `PREPARE TRANSACTION` with a decision log on the metadata DB. The decision insert (`txn_id` primary key) is the commit point.
- Blocking is real. A coordinator that dies after PREPARE leaves row locks held until recovery resolves them: about 6 s locally, `prepared_age_threshold_ms` plus a scan (E5). Requests touching those cells get lock timeouts (409) meanwhile.
- Presumed abort plus the "decision race": recovery and coordinator both try to insert the decision, and whoever inserts first wins; the loser reads the stored decision. The coordinator must never blindly roll back after losing.
- Postgres GIDs are cluster-wide, so a leftover prepared transaction from one test database blocked another (error 42710). Lesson: unique IDs per test and cleanup of prepared transactions.

## Consistency vs availability
- Safety comes before liveness: the decision log being unreachable returns 503 and leaves prepared transactions for recovery, rather than guessing.
- Routing-table reload is eventual (once a second): for up to a second after a re-seed a coordinator can route with the old map. This matters only when placement changes under load; the runner waits 2.5 s after seeding.

## Idempotency and retries
- Retry reasons: lock timeout (same path, back off), unique violation (start one slot later), shard error (same path). All share one `max_attempts` budget.
- Full-jitter backoff vs no backoff vs no retries is E1's retry-policy comparison.
- Transaction IDs include the boot time so restarts never reuse IDs. On AWS, replicas derive their ID from the host name (`auto`).

## Observability
- Server-side Prometheus metrics (requests by result, latency by single/cross shard, 2PC outcomes, retries, recovery actions, per-shard commits) were the primary evidence. Load-generator numbers on AWS include the internet round trip.
- An independent checker is the ground truth for correctness after every run: N/N runs reconciled.
- Small operational traps: a stale bind mount made Prometheus see no targets. Always check `up` before measuring.

## Cost-aware cloud design
- The Learner Lab forbids IAM role creation and Cloud Map, so we used `LabRole` and literal database IPs from a two-stage deploy.
- Postgres as Fargate tasks instead of RDS: about a minute to start, cents per hour, one `destroy`. No NAT gateway (public subnets, SGs admit only the operator IP).
- Every session ends with `destroy.sh` plus `leftovers.sh` under a `trap`. Spend is estimated from wall time (`cost_estimate.sh`).
