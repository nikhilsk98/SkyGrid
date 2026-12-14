#!/usr/bin/env bash
# E5 local part: crash the coordinator right after PREPARE and right after the
# decision is logged (CRASH_AFTER), REPS runs each, using scripts/crash_test.sh.
# Results: experiments/raw/e5/local-<point>/run<k>/result.json
set -euo pipefail
cd "$(dirname "$0")/../.."
REPS="${REPS:-3}"
make build >/dev/null
for point in prepare decision; do
  for k in $(seq 1 "$REPS"); do
    out="experiments/raw/e5/local-$point/run$k"
    rm -rf "$out"; mkdir -p "$out"
    SEED="$k" scripts/crash_test.sh "$point" "$out" > "$out/crash_test.txt" 2>&1
    python3 - "$out/result.json" "$point" "$k" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
keys = ("prepared_at_crash", "time_to_resolve_ms", "requests_without_answer", "checker_ok")
print(f"{sys.argv[2]} run{sys.argv[3]}:", {k: d.get(k) for k in keys})
PY
  done
done
