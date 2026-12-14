#!/usr/bin/env bash
# Phase 1 checkpoint: single-shard core under load.
#
#   1. Reset the databases and run the Phase 0 checks.
#   2. Build the binaries and start the coordinator.
#   3. Uniform run, then the safety checker (must exit 0).
#   4. Reset again, restart the coordinator, hot-spot run, checker (must exit 0).
#   5. Print the two runs side by side.
#
# Usage: make checkpoint1            (30 s at 200 req/s, 1000 drones)
#        SHORT=1 make checkpoint1    (5 s at 50 req/s, 200 drones; used in CI)
# Optional: SEED=42 (default), PLACEMENT_ARGS="-shards 4 -placement scattered", PORT=8080 (coordinator port; use another if 8080 is taken)
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ "${SHORT:-0}" == "1" ]]; then
  DURATION=5s RATE=50 DRONES=200
else
  DURATION=30s RATE=200 DRONES=1000
fi
SEED="${SEED:-42}"
PLACEMENT_ARGS="${PLACEMENT_ARGS:--shards 4 -placement scattered}"
STAMP="$(date +%Y%m%d-%H%M%S)"
UNIFORM_DIR="results/phase1-${STAMP}-uniform"
HOTSPOT_DIR="results/phase1-${STAMP}-hotspot"
PORT="${PORT:-8080}"
BASE_URL="http://localhost:${PORT}"
HEALTH_URL="${BASE_URL}/health"
export SKYGRID_COORDINATOR_LISTEN_ADDR=":${PORT}"

COORD_PID=""

# stop_coordinator sends SIGTERM and waits for the graceful shutdown.
stop_coordinator() {
  if [[ -n "$COORD_PID" ]] && kill -0 "$COORD_PID" 2>/dev/null; then
    kill -TERM "$COORD_PID" 2>/dev/null || true
    wait "$COORD_PID" 2>/dev/null || true
  fi
  COORD_PID=""
}
trap stop_coordinator EXIT

step() { echo; echo "==> $*"; }

reset_databases() {
  step "Resetting databases (make reset waits until every container is healthy)"
  make reset
  make verify
  step "Routing seed: $PLACEMENT_ARGS"
  # shellcheck disable=SC2086 # word splitting of the flag list is intended
  ./bin/seed $PLACEMENT_ARGS
}

# start_coordinator DIR: start in the background, log to DIR/coordinator.log,
# and wait up to 15 s for /health.
start_coordinator() {
  local dir="$1"
  mkdir -p "$dir"
  step "Starting coordinator (log: $dir/coordinator.log)"
  ./bin/coordinator >"$dir/coordinator.log" 2>&1 &
  COORD_PID=$!
  for _ in $(seq 1 30); do
    if ! kill -0 "$COORD_PID" 2>/dev/null; then
      echo "coordinator exited during startup (is port $PORT free?):"; tail -20 "$dir/coordinator.log"
      return 1
    fi
    if [[ "$(curl -fsS "$HEALTH_URL" 2>/dev/null)" == *'"status":"ok"'* ]]; then
      echo "coordinator healthy (pid $COORD_PID)"
      return 0
    fi
    if ! kill -0 "$COORD_PID" 2>/dev/null; then
      echo "coordinator exited during startup:"; tail -20 "$dir/coordinator.log"
      return 1
    fi
    sleep 0.5
  done
  echo "coordinator not healthy after 15 s:"; tail -20 "$dir/coordinator.log"
  return 1
}

# run_load DIR [extra simulator flags...]
run_load() {
  local dir="$1"; shift
  step "Simulator: $DURATION at $RATE req/s, $DRONES drones, seed $SEED $*"
  ./bin/simulator -duration "$DURATION" -rate "$RATE" -drones "$DRONES" -seed "$SEED" -url "$BASE_URL" -out "$dir" "$@"
}

# run_checker DIR: prints the report and saves it; returns the checker's exit code.
run_checker() {
  local dir="$1" code=0
  step "Safety checker"
  ./bin/checker -json >"$dir/checker.json" || code=$?
  ./bin/checker | tee "$dir/checker.txt" || true
  return "$code"
}

# --- 1-2. Binaries and clean slate -------------------------------------------
step "Building binaries into bin/"
make build
reset_databases

# --- 3. Uniform run ----------------------------------------------------------
start_coordinator "$UNIFORM_DIR"
run_load "$UNIFORM_DIR"
stop_coordinator
uniform_check=0
run_checker "$UNIFORM_DIR" || uniform_check=$?

# --- 4. Hot-spot run on a clean slate -----------------------------------------
reset_databases
start_coordinator "$HOTSPOT_DIR"
run_load "$HOTSPOT_DIR" -hot-spot
stop_coordinator
hotspot_check=0
run_checker "$HOTSPOT_DIR" || hotspot_check=$?

# --- 5. Side-by-side table ----------------------------------------------------
step "Results: uniform vs hot-spot"
U="$UNIFORM_DIR/summary.json" H="$HOTSPOT_DIR/summary.json"
checker_label() { if [[ "$1" == "0" ]]; then echo "OK (0 violations)"; else echo "FAILED (exit $1)"; fi; }
if command -v jq >/dev/null 2>&1; then
  row() { printf "%-24s %20s %20s\n" "$1" "$(jq -r "$2" "$U")" "$(jq -r "$2" "$H")"; }
  printf "%-24s %20s %20s\n" "metric" "uniform" "hotspot"
  row "offered req/s"    .offered_rps
  row "achieved req/s"   .achieved_rps
  for s in RESERVED CONFLICT UNAVAILABLE INVALID DROPPED TRANSPORT_ERROR; do
    row "$s" ".counts.$s"
  done
  row "latency p50 ms"   .latency_all.p50_ms
  row "latency p95 ms"   .latency_all.p95_ms
  row "latency p99 ms"   .latency_all.p99_ms
  row "mean attempts"    .mean_attempts
  row "mean delay slots" .mean_delay_slots
  printf "%-24s %20s %20s\n" "checker" "$(checker_label "$uniform_check")" "$(checker_label "$hotspot_check")"
  hot_attempts="$(jq -r .mean_attempts "$H")"
  hot_delay="$(jq -r .mean_delay_slots "$H")"
else
  go run ./scripts/summarytable "$U" "$H" "$uniform_check" "$hotspot_check"
  hot_attempts="" hot_delay=""
fi
echo
echo "Results: $UNIFORM_DIR  $HOTSPOT_DIR"

if [[ -n "${hot_attempts}" ]]; then
  if awk -v a="$hot_attempts" -v d="$hot_delay" 'BEGIN { exit !(a > 1 && d > 0) }'; then
    echo "Hot-spot run shows contention (mean attempts $hot_attempts > 1, mean delay slots $hot_delay > 0)."
  else
    echo "NOTE: hot-spot run shows little contention (mean attempts $hot_attempts, mean delay slots $hot_delay)."
  fi
fi

reserved_of() { grep -c ',RESERVED,' "$1/requests.csv" || true; }
if [[ "$(reserved_of "$UNIFORM_DIR")" == "0" || "$(reserved_of "$HOTSPOT_DIR")" == "0" ]]; then
  echo "Phase 1 checkpoint FAILED (a run reserved nothing; check the coordinator log)"
  exit 1
fi
if [[ "$uniform_check" != "0" || "$hotspot_check" != "0" ]]; then
  echo "Phase 1 checkpoint FAILED (checker exit codes: uniform $uniform_check, hotspot $hotspot_check)"
  exit 1
fi
echo "Phase 1 checkpoint PASSED"
