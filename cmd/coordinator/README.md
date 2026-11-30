# coordinator
Stateless HTTP service. Computes paths, routes cells to shards via the cached
routing table, and runs single-shard transactions or 2PC.
Phase 1: single shard. Phase 2: sharding + 2PC. Spec: `docs/design.md` sections 2-5,
API: `docs/api.md`.

## Running

```bash
make up                 # databases must be running
make run-coordinator    # = go run ./cmd/coordinator
```

By default the coordinator serves `POST /reserve` and `GET /health` on
`coordinator.listen_addr` (`:8080`) until SIGINT or SIGTERM. On a signal it
stops accepting connections, lets in-flight requests finish for up to 10 s,
then closes its database pools.

Startup fails if shard 0 or the metadata DB is unreachable. Other shards that
are unreachable are logged as warnings (Phase 1 only uses shard 0).

Flags:

| flag | meaning |
|---|---|
| `-config PATH` | config file (default `config/skygrid.yaml`) |
| `-check-config` | load and validate the config, print it with passwords redacted, and exit 0 |

Every setting can be overridden with `SKYGRID_<SECTION>_<KEY>` environment
variables, e.g. `SKYGRID_COORDINATOR_LOCK_TIMEOUT_MS=50`.

## Code map

`main.go` only wires things together:
config -> `internal/grid` -> `internal/txnid` -> `internal/store` ->
`internal/router` -> `internal/metadata` -> `internal/reserve` -> `internal/httpapi`.
