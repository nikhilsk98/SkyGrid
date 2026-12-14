# 1. Code

- Repository: https://github.com/nikhilsk98/SkyGrid. The README introduces the project and why we built it.
- Release with the report and slides attached: tag `final-submission`.
- Source snapshot of that tag: `SkyGrid-source/` at the top of the submission ZIP.
- Activity over time: the commit history, pull requests #1-#11, and the commit-activity chart in `../2-project-management/`.
- Experiment code: `experiments/e1`-`e5`, each with `run.sh`, `config.yaml`, `analyze.py` and a README. It uses `loadtest/locustfile.py`, `experiments/skyrun.py`, `experiments/plot_all.py`, and `infra/` for AWS.

Main components:

| Path | What |
|---|---|
| `cmd/coordinator`, `internal/reserve` | Reservation service: path rule, retries, 2PC with the decision log |
| `cmd/recovery`, `internal/recovery` | Resolves in-doubt prepared transactions (presumed abort, decision race) |
| `cmd/checker`, `internal/checker` | Independent safety checker (double booking, partial commits, leftovers) |
| `internal/router`, `internal/placement`, `cmd/seed` | Versioned routing table; scattered and neighbor placement |
| `cmd/ops` | Migrate, reset, seed and check, as a CLI or a small HTTP service |
| `infra/` | Terraform for ECS Fargate (ARM64) and the deploy/destroy scripts |
