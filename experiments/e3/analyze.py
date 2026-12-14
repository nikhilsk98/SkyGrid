"""Aggregates experiments/raw/e3/*/run*/summary.json into results.csv and
results.json in this folder (mean and per-run values per configuration)."""
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from analyze_common import analyze  # noqa: E402

if __name__ == "__main__":
    analyze("e3")
