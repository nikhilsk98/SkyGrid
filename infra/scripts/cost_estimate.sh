#!/usr/bin/env bash
# Estimated spend of a deploy session from its wall-clock time.
# Prices: us-east-1 on-demand, Fargate Linux/ARM64 (Graviton).
# Usage: cost_estimate.sh [minutes]   (default: since state/session_start)
source "$(dirname "$0")/common.sh"
if [[ -n "${1:-}" ]]; then MIN="$1"; else
  start=$(cat "$STATE_DIR/session_start" 2>/dev/null || date +%s)
  end=$(cat "$STATE_DIR/session_end" 2>/dev/null || date +%s)
  MIN=$(( (end - start) / 60 ))
fi
# Peak footprint (vCPU, GB): 5 DBs 0.5/1, coordinators 0.5/1 each, recovery .25/.5, ops .25/.5
COORDS="${COORDINATOR_COUNT:-2}" DBS="${DB_TASKS:-5}"
python3 - "$MIN" "$COORDS" "$DBS" <<'PY'
import sys
mins, coords, dbs = float(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3])
h = mins / 60
vcpu = dbs*0.5 + coords*0.5 + 0.25 + 0.25
gb = dbs*1 + coords*1 + 0.5 + 0.5
tasks = dbs + coords + 2
fargate = h * (vcpu*0.03238 + gb*0.00356)
alb = h * (0.0225 + 1*0.008)          # hourly + ~1 LCU
ipv4 = h * (tasks + 2) * 0.005        # one public IPv4 per task + 2 for the ALB
logs = 0.05                           # CloudWatch ingest, well under 100 MB
total = fargate + alb + ipv4 + logs
print(f"minutes={mins:.0f} vcpu={vcpu} gb={gb} fargate=${fargate:.2f} alb=${alb:.2f} ipv4=${ipv4:.2f} logs=${logs:.2f} total=${total:.2f}")
PY
