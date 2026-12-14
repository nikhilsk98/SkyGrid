# 1. Code

- **Repository:** https://github.com/nikhilsk98/SkyGrid. The project `README.md` (repository root) introduces the project and why we built it.
- **Release:** https://github.com/nikhilsk98/SkyGrid/releases/tag/final-submission
- **Source snapshot:** in the ZIP, the full source is the `SkyGrid-source/` folder.
- **Activity over time:** the commit history and pull requests on GitHub
  (https://github.com/nikhilsk98/SkyGrid/commits/main, https://github.com/nikhilsk98/SkyGrid/pulls?q=is%3Apr).

## Where the experiment code lives

Paths are relative to the repository root (or `SkyGrid-source/` in the ZIP).

| Path | What |
|---|---|
| `experiments/e1` - `experiments/e5` | One folder per experiment: runner (`run.sh`), configuration (`config.yaml`), analysis (`analyze.py`), results |
| `experiments/run_experiment.py` | Runs every configuration of an experiment (reset, seed, load, checker per run) |
| `loadtest/locustfile.py` | Locust workload |
| `experiments/plot_all.py` | Draws the charts in `experiments/figures/` |
| `infra/` | Terraform (`infra/terraform/`) and deploy/destroy scripts (`infra/scripts/`) for AWS |

## Main components

| Path | What |
|---|---|
| `cmd/coordinator`, `internal/reserve` | Coordinator and reservation logic, including two-phase commit with the decision log |
| `cmd/recovery`, `internal/recovery` | Recovery service for in-doubt prepared transactions |
| `cmd/checker`, `internal/checker` | Independent safety checker run after every experiment run |
| `internal/router`, `internal/placement`, `cmd/seed` | Routing table router, region-to-shard placement, seed tool |
| `cmd/ops` | Ops tool: migrate, reset, seed and check |
| `infra/` | AWS infrastructure (ECS Fargate) |
