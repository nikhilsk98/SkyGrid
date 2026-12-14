# SkyGrid

A sharded airspace reservation system for delivery drones.

Before it flies, a drone reserves every (cell, time slot) on its path. The
city is a 100 × 100 grid of cells with 1-second slots, split into 20 logical
regions that are mapped onto Postgres shards. A path that crosses shards is
committed atomically with **two-phase commit** and a **decision log**. A
**recovery service** resolves transactions left in doubt when a coordinator
dies. An independent **checker** verifies after every run that no two drones
ever hold the same cell at the same time.

**Why we built it.** Airspace reservation has a safety property that is easy to
state and check. It has natural contention (hot spots around depots), and
paths cross partitions, which forces distributed transactions. That makes it a
compact vehicle for the course topics: partitioning, distributed transactions
and their blocking behaviour, retries under contention, failure recovery,
observability and cost-aware cloud deployment.

- **Submission index:** [`README_SUBMISSION.md`](README_SUBMISSION.md) · **Code (component 1):** [`1-code/README.md`](1-code/README.md)
- **Experiments report (PDF):** [`3-experiments-report/experiments-report.pdf`](3-experiments-report/experiments-report.pdf)
- **Slides (PDF):** [`5-presentation-slides/slides.pdf`](5-presentation-slides/slides.pdf)
- **Project management:** [`2-project-management/project-management.md`](2-project-management/project-management.md)
- **Community engagement:** [Piazza post](https://piazza.com/class/mtjky38bxxi60o/post/1220) · [`4-community-engagement/README.md`](4-community-engagement/README.md)
- **Design contract:** [`docs/design.md`](docs/design.md) · **API:** [`docs/api.md`](docs/api.md) · **Demo script:** [`docs/demo.md`](docs/demo.md)

## Architecture

```mermaid
flowchart LR
  L[Locust / simulator] -->|POST /reserve| ALB[ALB :80]
  ALB --> C1[coordinator 1]
  ALB --> C2[coordinator 2]
  subgraph shards[Postgres shards]
    S0[(shard 0)]
    S1[(shard 1)]
    S2[(shard 2)]
    S3[(shard 3)]
  end
  M[(metadata DB<br/>routing_table · decision_log · flights)]
  C1 & C2 -->|single-shard txn or<br/>PREPARE / COMMIT PREPARED| shards
  C1 & C2 -->|routing reload · decision insert| M
  R[recovery] -->|scan pg_prepared_xacts| shards
  R -->|claim ABORT / read decision| M
  P[Prometheus + Grafana<br/>laptop] -.->|scrape /metrics| C1 & C2 & R
  O[ops service] -->|migrate · reset · seed · check| shards & M
```

## Key design decisions

- **Logical regions on physical shards.** 20 regions → N shards through a
  versioned `routing_table` that coordinators reload every second. Placement
  is a knob: `scattered` (`region % N`) or `neighbor` (`region·N/20`, which keeps
  adjacent regions together). See `internal/placement` and `cmd/seed`.
- **2PC with a decision log and presumed abort.**
  - A path on one shard is a plain local transaction.
  - A path on several shards is prepared on every participant (`PREPARE TRANSACTION 'skygrid:<txn>'`). The coordinator then inserts COMMIT into `decision_log` on the metadata DB, and that insert is the commit point. Only then does it run `COMMIT PREPARED` everywhere.
  - Without a decision, a transaction is aborted.
- **The recovery race.**
  - Recovery claims ABORT for prepared transactions older than 5 s with the same primary-key insert.
  - Whoever inserts first wins. The loser reads the stored decision and follows it, so a coordinator never rolls back a transaction that recovery committed, and vice versa.
- **Retries under contention.**
  - Lock timeout: back off and retry the same path.
  - Cell already taken: start one slot later.
  - Shard error: retry the same path.
  - All three share one `max_attempts` budget, with full-jitter backoff.
- **Safety is enforced by the database.** The primary key on
  `(cell_id, time_slot)` makes double booking impossible on a shard, and 2PC
  makes it atomic across shards. The checker verifies both independently.

## Quick start (local)

Requirements: Go 1.27+, Docker with Compose v2, make.

```bash
cp .env.example .env
make up                      # metadata DB + 4 shards (ports 5440, 5450-5453)
make build                   # bin/coordinator recovery simulator checker seed ops
make verify                  # schema and connectivity check
bin/seed -shards 4 -placement scattered
SKYGRID_COORDINATOR_LISTEN_ADDR=:8081 bin/coordinator &
bin/recovery &
bin/simulator -url http://localhost:8081 -rate 100 -duration 20s -cross-shard-ratio 0.5
bin/checker                  # exit 0: no violations
make obs-up                  # Prometheus :9090, Grafana :3000 (dashboard "SkyGrid")
```

Tests: `make test` (unit), `make test-integration` (needs `make up`),
`make lint`, and `make checkpoint1` (uniform plus hot-spot load with the
checker; `SHORT=1` for a quick run).

## AWS deploy and destroy

ECS Fargate (ARM64) in us-east-1. It has Postgres tasks for the metadata DB
and 4 shards, coordinators behind an ALB, and recovery and ops services. No
NAT, RDS or service discovery. Details and lab notes: [`infra/README.md`](infra/README.md).

```bash
aws sts get-caller-identity          # lab credentials alive
trap infra/scripts/destroy.sh EXIT   # always tear down
infra/scripts/deploy.sh              # two-stage apply, arm64 images, migrations (~6 min)
infra/scripts/targets.sh &           # Prometheus targets for the AWS tasks
# ... experiments ...
infra/scripts/destroy.sh             # destroy + leftover check
infra/scripts/cost_estimate.sh       # estimated spend
```

## Reproduce the experiments

| # | Question | Command |
|---|---|---|
| E1 | Correctness under contention, retry policy | `TARGET=local experiments/e1/run.sh` |
| E2 | Cost of 2PC vs cross-shard share | `TARGET=aws experiments/e2/run.sh` |
| E3 | Placement: scattered vs neighbor | `TARGET=aws experiments/e3/run.sh` |
| E4 | Scaling: 1 / 2 / 4 shards | `TARGET=aws experiments/e4/run.sh` |
| E5 | Coordinator crash and recovery | `experiments/e5/run_local.sh` and `TARGET=aws experiments/e5/run.sh` |

Each run is reset → seed → Locust → drain → checker, repeated 3 times per
configuration. Server-side metrics come from Prometheus. Then run
`python experiments/plot_all.py` for the charts. See
[`experiments/README.md`](experiments/README.md).

## Repository map

```
cmd/            coordinator, recovery, simulator, checker, seed, ops
internal/       config, grid, txnid, db, store (incl. 2PC), router, placement,
                metadata (routing, decision log), reserve (algorithm + 2PC),
                recovery, retry, metrics, httpapi, sim, checker, testdb
migrations/     shard and metadata schemas (embedded for cmd/ops)
deploy/         Dockerfile, Prometheus (file_sd), Grafana dashboard
infra/          Terraform (ECS Fargate) and deploy/destroy/leftover/cost scripts
loadtest/       Locust workload (mirrors the simulator)
experiments/    e1..e5 configs, runners, analysis, figures, raw summaries
scripts/        checkpoint, crash test, fast reset, setup check
docs/           design, API, demo, lessons-learned notes
report/         HTML sources and build script for the report and slides
1-code/                 component 1: where the code and experiment code live
2-project-management/   project management (md + pdf)
3-experiments-report/   experiments report PDF and raw per-run data
4-community-engagement/ Piazza post link
5-presentation-slides/  slides PDF
README_SUBMISSION.md    index of the five submission components
```

## Team and ownership

Team: Nikhil Shivakumar · Aqeel Zaman · Anuj Chobe

| Work package | Owner label |
|---|---|
| Fixes: checkpoint and CI (PR #4) | Anuj Chobe |
| Routing table and router (PR #5) | Aqeel Zaman |
| Two-phase commit (PR #6) | Anuj Chobe |
| Recovery service (PR #7) | Nikhil Shivakumar |
| Metrics and observability (PR #8) | Anuj Chobe |
| AWS infrastructure (PR #9) | Nikhil Shivakumar |
| Locust and experiment runners (PR #10) | Aqeel Zaman |
| Experiments, report, slides, docs | all |
