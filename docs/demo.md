# Live demo (about 2 minutes)

Shows the local stack, the Grafana dashboard, a coordinator crashing in the
middle of two-phase commit, recovery resolving the in-doubt transactions, and
the checker passing.

## Before the demo (not timed)

```bash
cp -n .env.example .env
make up obs-up build                 # 5 Postgres containers, Prometheus, Grafana, binaries
bin/ops reset && bin/ops seed -shards 4 -placement scattered
open http://localhost:3000/d/skygrid # Grafana, dashboard "SkyGrid" (anonymous viewer)
```

Port 8080 is often taken on laptops; the demo uses 8081 (Prometheus scrapes
8081, 8082 and 9101 from `deploy/prometheus/targets/local.json`).

## 1. Normal traffic (30 s)

```bash
SKYGRID_COORDINATOR_LISTEN_ADDR=:8081 bin/coordinator &      # terminal 1
bin/recovery -metrics-addr :9101 &                           # recovery service
bin/simulator -url http://localhost:8081 -rate 100 -duration 30s -cross-shard-ratio 0.5
```

Point at Grafana: throughput by result, p50/p99 single-shard vs cross-shard
(cross-shard is slower: PREPARE on every shard plus the decision insert), and
2PC commits per second.

## 2. Crash a coordinator mid-2PC (45 s)

```bash
kill %1                               # stop the normal coordinator
scripts/crash_test.sh prepare /tmp/demo-crash
```

The script starts a coordinator with `CRASH_AFTER=prepare`. The coordinator
exits (code 3) right after preparing a cross-shard transaction on every
participant, before any decision is logged. The output shows the prepared
transactions left on the shards:

```bash
docker compose exec shard-0 psql -U skygrid -d skygrid -c "SELECT gid, prepared FROM pg_prepared_xacts"
```

## 3. Recovery resolves it (20 s)

After `prepared_age_threshold_ms` (5 s), the recovery service inserts ABORT
into the decision log (presumed abort) and rolls the transactions back.
Grafana's "recovery actions" panel shows the rollbacks.
`/tmp/demo-crash/result.json` records `time_to_resolve_ms` and the actions.

Variant: `scripts/crash_test.sh decision /tmp/demo-crash2`. Here the COMMIT
decision was logged before the crash, so recovery commits instead.

## 4. Checker passes (10 s)

```bash
bin/checker            # exit 0: no double booking, no partial commit, no leftover prepared txns
```

## Cleanup

```bash
make obs-down down
```
