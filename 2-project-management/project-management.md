# SkyGrid: project management

Team: Nikhil Shivakumar, Aqeel Zaman, Anuj Chobe.

## 1. Design evolution

| Stage | Design | Why we moved on |
|---|---|---|
| 1. Proposal | Distributed web crawler | Mostly embarrassingly parallel; no crisp correctness property. |
| 2. Pivot | Drone airspace reservation: no two drones hold the same (cell, slot) | Easy-to-check invariant, natural hot spots, cross-partition paths force distributed transactions. |
| 3. Region servers | In-memory state + own write-ahead log per region | We would have built durability and locking ourselves before reaching cross-region atomicity. |
| 4. Postgres per region | Native 2PC (`PREPARE TRANSACTION`) with a coordinator decision log | Ties database count to the grid layout. |
| 5. Logical regions on shards | 20 regions → N shards via a versioned `routing_table`; presumed abort; recovery service | Final design (`docs/design.md`): shard count and placement become experiment knobs. |
| 6. AWS | ECS Fargate (ARM64), Postgres as tasks, coordinators behind an ALB | The lab account denies Cloud Map and IAM role creation and limits RDS. Fargate Postgres starts in ~1 min and costs cents per hour. |

## 2. Phases

| Phase | Delivered |
|---|---|
| 0 Setup | Design and API contracts, config, docker compose (metadata + 4 shards), CI |
| 1 Single-shard core | Coordinator `POST /reserve`, retries, simulator, checker, checkpoint script |
| 2 Sharding and 2PC | Routing table, placement maps, seed tool, 2PC with decision log (PRs #5, #6) |
| 3 Fault tolerance | Recovery service, `CRASH_AFTER` hooks, crash test (PR #7) |
| 4 Observability and cloud | Prometheus/Grafana (PR #8); Terraform for Fargate, `ops` service (PR #9) |
| 5 Experiments | Locust workload, E1-E5 runners, 3 repetitions per configuration (PR #10) |
| 6 Report and demo | Experiments report, slides, README, demo script |

## 3. Who worked on what

| Work package | Scope | Owner |
|---|---|---|
| Phase 0-1 base | Project skeleton, grid package, Postgres internals, config | Nikhil, Anuj, Aqeel |
| Phase 1 coordinator | Reserve service, HTTP API, retry/backoff | Anuj |
| Phase 1-3 tooling | Simulator, checker, CI | Nikhil |
| B: checkpoint and CI fixes (PR #4) | Checkpoint flag bug, stricter health checks | Anuj |
| C1: routing table and router (PR #5) | Placement maps, versioned routing, seed tool | Aqeel |
| C2: two-phase commit (PR #6) | PREPARE/COMMIT PREPARED, decision log, checker rules | Anuj |
| D1: recovery service (PR #7) | Presumed abort, decision race, crash hooks | Nikhil |
| D2: metrics and observability (PR #8) | Prometheus metrics, Grafana | Anuj |
| E: AWS infrastructure (PR #9) | Terraform, Fargate, deploy/destroy, ops service | Nikhil |
| F: Locust and experiment runners (PR #10) | Workload, runners, analysis, plots | Aqeel |
| G-H: experiments, report, slides, docs | Runs, report, slides, docs | all |

The table shows who owned each work package. The commit history (`git log --all`) shows who committed it:
Aqeel committed the Postgres internals, the config and package definitions, and merged the Phase 1 coordinator
branch; Anuj committed the grid package and the Phase 1 reservation service (HTTP API, retry/backoff); Nikhil
committed the base project, the Phase 0 build/CLI/CI, the simulator/checker/CI, and the integration of work
packages B-H (PRs #4-#11). Aqeel also committed the final restructure of the submission layout.

## 4. Problems and fixes

| Problem | Fix |
|---|---|
| Transaction IDs reused after a coordinator restart | IDs are `<coordinator>-<boot_ms>-<counter>`; `SKYGRID_COORDINATOR_ID=auto` on AWS. |
| Checkpoint script used a removed flag and "passed" against another service on :8080 | Strict health check (`"status":"ok"` + live PID); fail on zero reservations; runs in CI. |
| Repo in an iCloud-synced folder: timeouts and stale files | Fresh clone outside iCloud. |
| AWS lab limits (no IAM roles, no Cloud Map, limited RDS, S3 policy) | Fargate Postgres, `LabRole` data source, DB IPs via generated tfvars; every session ends with `destroy.sh` + leftover check under `trap`. |
| Coordinators crash-looped before the schema existed | `deploy.sh` migrates through the ops service first. |
| Stale Prometheus bind mount saw no targets | Recreate the container; the runner checks targets before measuring. |

## 5. What we would do differently

- Smoke-deploy to AWS in week one; every lab restriction cost time late.
- Write the checker before the protocol: it caught partial cross-shard commits early.
- Run the load generator inside the VPC so client latency excludes internet round trips.

AWS spend (`infra/scripts/cost_estimate.sh`): ≈ $0.41 for ~88 min of AWS.
