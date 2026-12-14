# 1. Code

- **Repository:** https://github.com/nikhilsk98/SkyGrid (its README introduces the project and why we built it)
- **Release:** https://github.com/nikhilsk98/SkyGrid/releases/tag/final-submission (report, slides and this ZIP attached)
- **Source snapshot in the ZIP:** `SkyGrid-source/` at the top level of the submission ZIP (a `git archive` of the tagged commit)
- **Activity over time:** the commit history and pull requests #1-#11
  (https://github.com/nikhilsk98/SkyGrid/pulls?q=is%3Apr); who committed what is summarized in
  [`../2-project-management/project-management.md`](../2-project-management/project-management.md)

## Experiment code

Paths are relative to the repository root (or `SkyGrid-source/` in the ZIP).

| Path | What |
|---|---|
| `experiments/e1` - `experiments/e5` | One folder per experiment: `config.yaml`, `run.sh`, `analyze.py`, `results.csv`, README with the outcome |
| `loadtest/locustfile.py` | Locust workload used by every experiment |
| `experiments/run_experiment.py`, `experiments/skyrun.py` | Runner: reset, seed, load, drain, checker, metrics per run |
| `experiments/plot_all.py` | Regenerates every chart in `experiments/figures/` |
| `infra/` | Terraform for ECS Fargate (ARM64) and the deploy, destroy, leftover-check and cost scripts |

## Main components

| Path | What |
|---|---|
| `cmd/coordinator`, `internal/reserve` | Reservation service: path rule, retries, 2PC with the decision log |
| `cmd/recovery`, `internal/recovery` | Resolves in-doubt prepared transactions (presumed abort, decision race) |
| `cmd/checker`, `internal/checker` | Independent safety checker (double booking, partial commits, leftovers) |
| `internal/router`, `internal/placement`, `cmd/seed` | Versioned routing table; scattered and neighbor placement |
| `internal/store`, `internal/metadata`, `migrations/` | Per-shard Postgres access (incl. PREPARE / COMMIT PREPARED), routing table and decision log |
| `cmd/ops` | Migrate, reset, seed and check, as a CLI or a small HTTP service |
| `cmd/simulator`, `internal/sim` | Go load simulator used for local checkpoints and crash tests |
| `deploy/` | Dockerfile, Prometheus and Grafana configuration |
