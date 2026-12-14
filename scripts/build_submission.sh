#!/usr/bin/env bash
# Refreshes 3-experiments-report/raw from experiments/ and builds the submission ZIP:
#   README_SUBMISSION.md, 1-code/ .. 5-presentation-slides/, SkyGrid-source/ (git archive of HEAD).
# PDFs are built first with: python report/build.py
#   and: python docs/tools/md2pdf.py 2-project-management/project-management.md 2-project-management/project-management.pdf
# Usage: scripts/build_submission.sh [OUT_ZIP]   (default ~/Downloads/SkyGrid-Final-Submission.zip)
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:-$HOME/Downloads/SkyGrid-Final-Submission.zip}"
mkdir -p "$(dirname "$OUT")"
OUT="$(cd "$(dirname "$OUT")" && pwd)/$(basename "$OUT")"
COMPONENTS=(README_SUBMISSION.md 1-code 2-project-management 3-experiments-report 4-community-engagement 5-presentation-slides)

for c in "${COMPONENTS[@]}"; do
  [[ -e "$c" ]] || { echo "missing $c" >&2; exit 1; }
done

# Raw data: per-run summaries, checker reports, client stats, aggregated CSVs.
# Non-destructive: files are added or updated, never deleted. Some committed raw
# files (locust_stats.csv, e5 sim/summary.json) are gitignored under experiments/raw
# and exist only in 3-experiments-report/raw on a fresh clone.
RAW=3-experiments-report/raw
put() {  # copy, normalizing CSV line endings to LF as committed
  if [[ "$1" == *.csv ]]; then tr -d '\r' < "$1" > "$2"; else cp "$1" "$2"; fi
}
for e in e1 e2 e3 e4 e5; do
  [[ -d "experiments/raw/$e" ]] || continue
  (cd "experiments/raw/$e" && find . -type f \( -name summary.json -o -name checker.json -o -name result.json \
      -o -name injection.json -o -name locust_stats.csv -o -name crash_test.txt \)) |
  while IFS= read -r f; do
    mkdir -p "$RAW/$e/$(dirname "$f")"
    put "experiments/raw/$e/$f" "$RAW/$e/$f"
  done
  for f in results.csv runs.csv; do
    if [[ -f "experiments/$e/$f" ]]; then mkdir -p "$RAW/$e"; put "experiments/$e/$f" "$RAW/$e/$f"; fi
  done
done

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
DEST="$TMP/SkyGrid-Final-Submission"
mkdir -p "$DEST"
cp -R "${COMPONENTS[@]}" "$DEST/"
git archive --format=tar --prefix=SkyGrid-source/ HEAD | tar -x -C "$DEST"
find "$DEST" -name .DS_Store -delete
rm -f "$OUT"
(cd "$DEST" && zip -qr "$OUT" . -x '*.DS_Store')
echo "wrote $OUT ($(du -h "$OUT" | cut -f1))"
