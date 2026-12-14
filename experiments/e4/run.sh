#!/usr/bin/env bash
# Runs experiment E4 (see README.md and config.yaml in this folder).
# TARGET=local|aws, REPS (3), RUN_S (60), WARMUP_S (10), DRY=1 for a 20 s dry run.
set -euo pipefail
cd "$(dirname "$0")/../.."
PY="${PYTHON:-python3}"
"$PY" experiments/run_experiment.py e4 "$@"
"$PY" experiments/e4/analyze.py
