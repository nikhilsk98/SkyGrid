#!/usr/bin/env bash
# Writes the Prometheus file_sd targets for the AWS coordinators and the
# recovery service (their public IPs; the SGs admit only the operator).
# Usage: targets.sh [once]   (default: loop every 15 s)
source "$(dirname "$0")/common.sh"
OUT="$REPO_DIR/deploy/prometheus/targets/aws.json"
write() {
  local coords rec
  coords=$(task_ips "$NAME-coordinator" public | sed 's/$/:8080/' | paste -sd, - | sed 's/,/","/g')
  rec=$(task_ips "$NAME-recovery" public | sed 's/$/:9101/' | paste -sd, - | sed 's/,/","/g')
  {
    echo '['
    [[ -n "$coords" ]] && printf '  {"targets": ["%s"], "labels": {"service": "coordinator", "env": "aws"}}' "$coords"
    [[ -n "$coords" && -n "$rec" ]] && echo ','
    [[ -n "$rec" ]] && printf '  {"targets": ["%s"], "labels": {"service": "recovery", "env": "aws"}}' "$rec"
    echo; echo ']'
  } > "$OUT.tmp" && mv "$OUT.tmp" "$OUT"
}
if [[ "${1:-}" == once ]]; then write; exit 0; fi
while true; do write || true; sleep 15; done
