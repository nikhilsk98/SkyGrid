#!/usr/bin/env bash
# Refreshes 3-experiments-report/raw from experiments/ and builds the submission ZIP:
#   2-..5-* component folders + SkyGrid-source/ (git archive of HEAD).
# PDFs are built first with: python report/build.py
#   and: python docs/tools/md2pdf.py 2-project-management/project-management.md 2-project-management/project-management.pdf
# Usage: scripts/build_submission.sh [OUT_ZIP]   (default ~/Downloads/SkyGrid-Final-Submission.zip)
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:-$HOME/Downloads/SkyGrid-Final-Submission.zip}"

# Raw data: per-run summaries, checker reports, client stats, aggregated CSVs.
RAW=3-experiments-report/raw
rm -rf "$RAW"; mkdir -p "$RAW"
for e in e1 e2 e3 e4 e5; do
  [[ -d "experiments/raw/$e" ]] || continue
  mkdir -p "$RAW/$e"
  rsync -a --prune-empty-dirs --include='*/' --include='summary.json' --include='checker.json' \
    --include='result.json' --include='injection.json' --include='locust_stats.csv' --include='crash_test.txt' \
    --exclude='*' "experiments/raw/$e/" "$RAW/$e/"
  for f in results.csv runs.csv; do
    [[ -f "experiments/$e/$f" ]] && cp "experiments/$e/$f" "$RAW/$e/$f"
  done
done

TMP=$(mktemp -d)
DEST="$TMP/SkyGrid-Final-Submission"
mkdir -p "$DEST"
cp -R 2-project-management 3-experiments-report 5-presentation-slides "$DEST/"
git archive --format=tar --prefix=SkyGrid-source/ HEAD | tar -x -C "$DEST"
rm -f "$OUT"
(cd "$TMP" && zip -qr "$OUT" SkyGrid-Final-Submission -x '*.DS_Store')
rm -rf "$TMP"
echo "wrote $OUT ($(du -h "$OUT" | cut -f1))"
