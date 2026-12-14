#!/usr/bin/env bash
# Assembles submission/ from the current tree and builds the ZIP:
#   submission/ (labeled components) + SkyGrid-source/ (git archive of HEAD).
# Usage: scripts/build_submission.sh [OUT_ZIP]   (default ~/Downloads/SkyGrid-Final-Submission.zip)
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:-$HOME/Downloads/SkyGrid-Final-Submission.zip}"
SUB=submission

cp report/experiments-report.pdf "$SUB/3-experiments-report/experiments-report.pdf"
cp report/slides.pdf "$SUB/5-presentation-slides/slides.pdf"
cp docs/project-management.md "$SUB/2-project-management/project-management.md"
cp docs/project-management.pdf "$SUB/2-project-management/project-management.pdf"
cp docs/img/commit-activity.png "$SUB/2-project-management/commit-activity.png"
sed -i.bak 's#(img/commit-activity.png)#(commit-activity.png)#' "$SUB/2-project-management/project-management.md" && rm -f "$SUB/2-project-management/project-management.md.bak"

# Raw data: per-run summaries, checker reports, client stats, aggregated CSVs.
RAW="$SUB/3-experiments-report/raw"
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
mkdir -p "$TMP/SkyGrid-Final-Submission"
cp -R "$SUB"/. "$TMP/SkyGrid-Final-Submission/"
git archive --format=tar --prefix=SkyGrid-source/ HEAD | tar -x -C "$TMP/SkyGrid-Final-Submission"
rm -f "$OUT"
(cd "$TMP" && zip -qr "$OUT" SkyGrid-Final-Submission)
rm -rf "$TMP"
echo "wrote $OUT ($(du -h "$OUT" | cut -f1))"
