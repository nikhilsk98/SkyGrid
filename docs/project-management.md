# SkyGrid: project management

How SkyGrid moved from a first proposal to the final system: the design
evolution, the phase plan and what each phase delivered, who worked on what,
and the problems we hit along the way.

Team: Nikhil Shivakumar, Anuj Chobe, Aqeel Zaman.

## 1. Design evolution

| Stage | Design | Why we moved on |
|---|---|---|
| 1. Proposal | A distributed web crawler. | Hard to show a crisp correctness property. Crawling is mostly embarrassingly parallel, so there was little need for cross-node coordination. |
| 2. Pivot | Drone airspace reservation: drones reserve every (cell, time slot) on their path; no two drones may hold the same cell at the same time. | The safety invariant is easy to state and check, contention is natural (hot spots), and paths that cross partitions force distributed transactions. |
| 3. Region servers | One server per region, keeping in-memory state with its own write-ahead log. | We would have had to build durability, locking and crash recovery ourselves before reaching the interesting part (cross-region atomicity). |
| 4. Postgres per region, native 2PC | Each region is a Postgres database; cross-region paths use `PREPARE TRANSACTION` / `COMMIT PREPARED`; a coordinator logs the decision. | Postgres gives durable prepared transactions and row locks. But one database per region ties the number of databases to the grid layout. |
| 5. Logical regions on physical shards | 20 logical regions mapped to N shards through a versioned `routing_table`, with `scattered` and `neighbor` placements. There is a decision log with presumed abort and a recovery service that races the coordinator on the decision insert. | Shard count and placement become experiment knobs without touching the grid. This is the design in `docs/design.md`. |
| 6. AWS deployment | The plan was EC2 instances plus RDS. The final deployment is ECS Fargate (ARM64) with Postgres running as Fargate tasks, coordinators behind an ALB, recovery and ops services, and a laptop-side Prometheus and Grafana. | The lab account denies Cloud Map and IAM role creation, and limits RDS classes. Postgres on Fargate needs no instance management, comes up in about a minute, costs cents per hour, and is torn down with one `terraform destroy`. The whole experiment session was estimated at well under $1 (section 5). |

## 2. Phases and what each delivered

| Phase | Goal | Delivered |
|---|---|---|
| 0 | Setup and contracts | `docs/design.md` and `docs/api.md` as the contract. Config loader with env overrides, transaction IDs, docker compose (metadata DB + 4 shards), Dockerfile, CI (build, lint, test, database setup). |
| 1 | Single-shard core | Coordinator `POST /reserve` with the path rule, full-jitter retries and an attempt budget. Simulator, checker (double booking, wrong region, flight path, leftover prepared transactions), checkpoint script. |
| 2 | Sharding and 2PC | Routing-table router with versioned reload; placement maps and seed tool; 2PC with a decision log; checker rules for partial commits (PRs #5, #6). |
| 3 | Fault tolerance | Recovery service: presumed abort and the decision race. `CRASH_AFTER` fault-injection hooks, crash test script (PR #7). |
| 4 | Observability and cloud | Prometheus metrics and Grafana dashboard (PR #8). Terraform for ECS Fargate, deploy and destroy scripts, `ops` service (PR #9). |
| 5 | Experiments | Locust workload, runners for E1-E5, three repetitions per configuration, server-side metrics from Prometheus (PR #10). |
| 6 | Report and demo | Experiments report, slides, README, this document, demo script (final PR). |

## 3. Who worked on what

Work packages carry an owner label: the person responsible for the package's
scope and review. Git history shows who committed. The early commits (grid,
Postgres internals, the Phase 1 coordinator) were made by Anuj and Aqeel.
The commits that implement work packages B-H in the final integration push
were made from Nikhil's account, including the packages labeled for Anuj and
Aqeel. The chart below shows that history as it is.

| Work package | Scope | Owner label | Committed by |
|---|---|---|---|
| Phase 0-1 base | Base project, grid package, Postgres internals, config | Nikhil, Anuj, Aqeel | each (see history) |
| Phase 1 coordinator | Reserve service, HTTP API, retry/backoff | Anuj | Anuj |
| Phase 1-3 tooling | Simulator, checker, CI | Nikhil | Nikhil |
| B: checkpoint and CI fixes (PR #4) | Checkpoint flag bug, stricter health checks, CI checkpoint | Anuj | Nikhil |
| C1: routing table and router (PR #5) | Placement maps, versioned routing, seed tool | Aqeel | Nikhil |
| C2: two-phase commit (PR #6) | PREPARE/COMMIT PREPARED, decision log, checker rules | Anuj | Nikhil |
| D1: recovery service (PR #7) | Presumed abort, decision race, crash hooks | Nikhil | Nikhil |
| D2: metrics and observability (PR #8) | Prometheus metrics, Grafana | Anuj | Nikhil |
| E: AWS infrastructure (PR #9) | Terraform, Fargate, deploy/destroy, ops service | Nikhil | Nikhil |
| F: Locust and experiment runners (PR #10) | Workload, runners, analysis, plots | Aqeel | Nikhil |
| G-H: experiments, report, slides, docs | Runs, report, slides, this document | all | Nikhil |

![Commits per week per author](img/commit-activity.png)

*Commits per week per author on all branches (`docs/tools/commit_activity.py`).
Several spellings of one person's name are merged.*

## 4. Problems we hit and how we fixed them

| Problem | Effect | Fix |
|---|---|---|
| Transaction IDs repeated after a coordinator restart | A restarted coordinator reused IDs (and therefore Postgres GIDs) still present in the decision log or as prepared transactions. | IDs are `<coordinator>-<boot_unix_ms>-<counter>`, so every boot gets a fresh prefix. On AWS, `SKYGRID_COORDINATOR_ID=auto` also makes replicas distinct. |
| Wrong shards in the API examples | `docs/api.md` showed regions on the wrong shards for the `region_id % 4` placement. | Corrected the examples, transaction IDs and conflict numbers. |
| Grid package path mismatch | The grid package was added outside the `internal/` layout the other packages used and imported. | Moved it under `internal/grid` (`refactor(grid): move grid package under internal/`). |
| Checkpoint script flag bug | The checkpoint started the coordinator with a removed `-serve` flag. It "passed" against an unrelated service on port 8080. | Removed the flag; added a `PORT` setting, a strict health check (`"status":"ok"` and a live PID), and failure on zero reservations. CI runs the checkpoint on every build. |
| Git identity problems | Commits appear under several names (`Nikhil`, `Nikhil Shivakumar`, `nikhilsk98`), and a laptop had a placeholder global email. | Repo-local identity with the GitHub no-reply address. The commit chart merges the aliases. |
| Repo in an iCloud-synced folder | Builds, `git` and Docker bind mounts timed out or saw stale files while iCloud synced. | Fresh clone outside iCloud (`~/Projects`). |
| AWS budget and lab limits | Learner Lab credits, about 4-hour sessions, no IAM role creation, no Cloud Map, limited RDS classes, and an S3 object-lock read denied by policy. | Fargate-hosted Postgres instead of RDS; `LabRole` through a data source; database IPs passed through generated tfvars; the S3 bucket managed with the CLI. Every session ends with `destroy.sh` plus a leftover check under a shell `trap`. |
| Schema ordering on first deploy | Coordinators crash-looped because they started before the schema existed. | `deploy.sh` migrates through the ops service before waiting for the coordinators. |
| Stale Prometheus bind mount | After the working tree was re-created, the Prometheus container saw an empty targets directory. | Recreate the container (`docker compose --profile obs up -d --force-recreate prometheus`); the runner checks targets before measuring. |

## 5. What we would do differently

- Start AWS earlier, with a tiny smoke deploy in week one. Every lab restriction we hit (IAM, Cloud Map, S3 policy) cost time late in the project.
- Agree on git identity and branch/PR rules on day one, and keep each person's work on their own commits.
- Write the checker before the protocol. It found the gaps (e.g. partial cross-shard commits not visible without the decision log) that would otherwise have reached the experiments.
- Keep the load generator off the laptop for cloud runs, for example on a small task in the same VPC, so client latency is not mixed with internet round trips.

## 6. Cost

AWS spend is estimated with `infra/scripts/cost_estimate.sh` from session wall
time and the task footprint. The figures are in the final summary and the
experiments report.
