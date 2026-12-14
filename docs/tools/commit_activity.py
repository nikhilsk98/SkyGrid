"""Commits per week per author from `git log --all`, as a stacked bar chart.

    python docs/tools/commit_activity.py   # writes docs/img/commit-activity.png

Author names are normalised (several spellings of the same person). Merge
commits are counted under whoever merged.
"""
import collections
import datetime as dt
import subprocess
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402

REPO = Path(__file__).resolve().parents[2]
ALIASES = {"nikhil": "Nikhil Shivakumar", "nikhil shivakumar": "Nikhil Shivakumar", "nikhilsk98": "Nikhil Shivakumar",
           "anuj k chobe": "Anuj Chobe", "anuj chobe": "Anuj Chobe", "aqeelzaman": "Aqeel Zaman", "aqeel zaman": "Aqeel Zaman"}
COLORS = {"Nikhil Shivakumar": "#2563eb", "Anuj Chobe": "#f97316", "Aqeel Zaman": "#16a34a"}


def main() -> None:
    out = subprocess.run(["git", "log", "--all", "--format=%ad|%an", "--date=short"], cwd=REPO,
                         capture_output=True, text=True, check=True).stdout
    counts: dict = collections.defaultdict(collections.Counter)
    for line in out.splitlines():
        day, author = line.split("|", 1)
        d = dt.date.fromisoformat(day)
        week = d - dt.timedelta(days=d.weekday())
        counts[week][ALIASES.get(author.strip().lower(), author.strip())] += 1
    weeks = sorted(counts)
    authors = sorted({a for c in counts.values() for a in c})
    fig, ax = plt.subplots(figsize=(6.5, 2.6))
    bottom = [0] * len(weeks)
    for a in authors:
        vals = [counts[w][a] for w in weeks]
        ax.bar([w.strftime("%b %d") for w in weeks], vals, bottom=bottom, label=a, color=COLORS.get(a, "#6b7280"))
        bottom = [b + v for b, v in zip(bottom, vals)]
    ax.set_ylabel("commits")
    ax.set_xlabel("week starting")
    ax.set_title("Commits per week per author (all branches)", fontsize=10, loc="left")
    ax.spines[["top", "right"]].set_visible(False)
    ax.legend(frameon=False, fontsize=8)
    fig.tight_layout()
    dest = REPO / "docs" / "img" / "commit-activity.png"
    fig.savefig(dest, dpi=200)
    print("wrote", dest)
    for w in weeks:
        print(w, dict(counts[w]))


if __name__ == "__main__":
    main()
