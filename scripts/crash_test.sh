#!/usr/bin/env bash
# Coordinator crash test (local Docker): crash a coordinator in the middle of
# two-phase commit, check that prepared transactions appear, that the
# recovery service resolves them, and that the safety checker passes.
#
# Usage: scripts/crash_test.sh [prepare|decision] [OUT_DIR]
# Env:   PORT=8081 RATE=50 DURATION=20s RATIO=0.5 SEED=1
#        RECOVERY_SCAN_MS=2000 RECOVERY_AGE_MS=5000
# Writes OUT_DIR/result.json plus logs, simulator output and checker JSON.
# Exit 0 when the checker is clean and nothing is left prepared.
set -euo pipefail
cd "$(dirname "$0")/.."

POINT="${1:-prepare}"
OUT="${2:-results/crash-$(date +%Y%m%d-%H%M%S)-$POINT}"
PORT="${PORT:-8081}" RATE="${RATE:-50}" DURATION="${DURATION:-20s}" RATIO="${RATIO:-0.5}" SEED="${SEED:-1}"
export SKYGRID_RECOVERY_SCAN_INTERVAL_MS="${RECOVERY_SCAN_MS:-2000}"
export SKYGRID_RECOVERY_PREPARED_AGE_THRESHOLD_MS="${RECOVERY_AGE_MS:-5000}"
export SKYGRID_COORDINATOR_LISTEN_ADDR=":$PORT"
mkdir -p "$OUT"
PIDS=()
cleanup() { for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; }
trap cleanup EXIT

now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }
prepared_count() {
  local n=0 c
  for s in 0 1 2 3; do
    c=$(docker compose exec -T "shard-$s" psql -U skygrid -d skygrid -tAc \
      "SELECT count(*) FROM pg_prepared_xacts WHERE gid LIKE 'skygrid:%' AND database = current_database()")
    n=$((n + c))
  done
  echo "$n"
}
meta_q() { docker compose exec -T metadata psql -U skygrid -d skygrid -tAc "$1"; }
wait_healthy() {
  for _ in $(seq 1 40); do
    [[ "$(curl -fsS "http://localhost:$PORT/health" 2>/dev/null)" == *'"status":"ok"'* ]] && return 0
    sleep 0.25
  done
  echo "coordinator not healthy"; return 1
}

[[ -x bin/coordinator && -x bin/seed && -x bin/recovery ]] || make build >/dev/null
scripts/fast_reset.sh >/dev/null
./bin/seed -shards 4 -placement scattered >"$OUT/seed.txt"

./bin/recovery >"$OUT/recovery.log" 2>&1 & PIDS+=($!)
CRASH_AFTER="$POINT" ./bin/coordinator >"$OUT/coordinator-crashing.log" 2>&1 & COORD=$!
wait_healthy
./bin/simulator -url "http://localhost:$PORT" -duration "$DURATION" -rate "$RATE" -seed "$SEED" \
  -cross-shard-ratio "$RATIO" -out "$OUT/sim" >"$OUT/simulator.txt" 2>"$OUT/simulator.log" & SIM=$!
LOAD_START=$(now_ms)

# Wait for the injected crash.
set +e
wait "$COORD"; CODE=$?
set -e
CRASH_MS=$(now_ms)
PREPARED_AT_CRASH=$(prepared_count)
echo "coordinator exited with $CODE after $(( CRASH_MS - LOAD_START )) ms; $PREPARED_AT_CRASH prepared transactions left"

# Restart a healthy coordinator (as an orchestrator would) and keep the load running.
./bin/coordinator >"$OUT/coordinator-restarted.log" 2>&1 & PIDS+=($!)
wait_healthy
RESTART_MS=$(now_ms)

# Wait until recovery resolved every prepared transaction.
RESOLVED_MS=""
for _ in $(seq 1 120); do
  if [[ "$(prepared_count)" == "0" ]]; then RESOLVED_MS=$(now_ms); break; fi
  sleep 0.2
done
wait "$SIM" || true

./bin/recovery -once -min-age 0s >>"$OUT/recovery.log" 2>&1 || true
set +e
./bin/checker -json >"$OUT/checker.json"; CHECK=$?
set -e
PREPARED_END=$(prepared_count)
REC_COMMIT=$(meta_q "SELECT count(*) FROM decision_log WHERE decided_by = 'recovery' AND decision = 'COMMIT'")
REC_ABORT=$(meta_q "SELECT count(*) FROM decision_log WHERE decided_by = 'recovery' AND decision = 'ABORT'")
RESOLVED_BY_COMMIT=$(grep -c '"decision":"COMMIT"' "$OUT/recovery.log" || true)
RESOLVED_BY_ROLLBACK=$(grep -c '"decision":"ABORT"' "$OUT/recovery.log" || true)

python3 - "$OUT" <<PY
import csv, json, sys
out = sys.argv[1]
rows = list(csv.DictReader(open(f"{out}/sim/requests.csv")))
crash, resolved = $CRASH_MS, ${RESOLVED_MS:-0}
def path_len(r): return abs(int(r["to_x"]) - int(r["from_x"])) + abs(int(r["to_y"]) - int(r["from_y"])) + 1
lost = [r for r in rows if r["status"] == "TRANSPORT_ERROR"]
window = [r for r in rows if crash <= int(r["sent_unix_ms"]) <= (resolved or crash)]
lock_409 = [r for r in window if r["status"] == "CONFLICT" and "lock timeout" in r["error"]]
checker = json.load(open(f"{out}/checker.json"))
res = {
  "crash_point": "$POINT", "exit_code": $CODE,
  "crash_after_load_ms": $CRASH_MS - $LOAD_START,
  "prepared_at_crash": $PREPARED_AT_CRASH,
  "coordinator_restart_ms": $RESTART_MS - $CRASH_MS,
  "time_to_resolve_ms": (resolved - crash) if resolved else None,
  "recovery_age_threshold_ms": $SKYGRID_RECOVERY_PREPARED_AGE_THRESHOLD_MS,
  "recovery_scan_interval_ms": $SKYGRID_RECOVERY_SCAN_INTERVAL_MS,
  "resolved_commit_actions": $RESOLVED_BY_COMMIT, "resolved_rollback_actions": $RESOLVED_BY_ROLLBACK,
  "recovery_decisions_commit": $REC_COMMIT, "recovery_decisions_abort": $REC_ABORT,
  "requests_without_answer": len(lost),
  "blocked_cell_slots_upper_bound": sum(path_len(r) for r in lost),
  "lock_timeout_409_while_blocked": len(lock_409),
  "requests_sent_while_blocked": len(window),
  "prepared_at_end": $PREPARED_END,
  "checker_exit": $CHECK, "checker_ok": checker["ok"],
  "checker_violations": sum(f["count"] for f in checker["violations"]),
  "checker_counts": checker["counts"],
}
json.dump(res, open(f"{out}/result.json", "w"), indent=2)
print(json.dumps(res, indent=2))
PY
[[ "$CHECK" == "0" && "$PREPARED_END" == "0" && -n "$RESOLVED_MS" ]]
