"""Charts for the report: mean of the runs as bars/lines, every run as a dot.
Writes experiments/figures/<name>.png (200 dpi) and .pdf.

    python experiments/plot_all.py
"""
from __future__ import annotations

import json
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402

ROOT = Path(__file__).resolve().parent
FIG = ROOT / "figures"
C1, C2, C3, INK, GRID = "#2563eb", "#f97316", "#16a34a", "#1f2937", "#e5e7eb"

plt.rcParams.update({
    "font.size": 9, "axes.edgecolor": "#9ca3af", "axes.labelcolor": INK, "xtick.color": INK,
    "ytick.color": INK, "axes.spines.top": False, "axes.spines.right": False,
    "axes.grid": True, "grid.color": GRID, "grid.linewidth": 0.6, "axes.axisbelow": True,
})


def data(exp: str):
    p = ROOT / exp / "results.json"
    if not p.exists():
        return None
    d = json.loads(p.read_text())
    return d["runs"], d["means"]


def save(fig, name: str) -> None:
    FIG.mkdir(exist_ok=True)
    fig.tight_layout()
    fig.savefig(FIG / f"{name}.png", dpi=200)
    fig.savefig(FIG / f"{name}.pdf")
    plt.close(fig)
    print("wrote", FIG / f"{name}.png")


def bars(ax, configs, runs, means, key, color, labels=None, offset=0.0, width=0.6, label=None):
    xs = range(len(configs))
    vals = [next(((m.get(key) or 0) for m in means if m["config"] == c), 0) for c in configs]
    ax.bar([x + offset for x in xs], vals, width=width, color=color, alpha=0.85, label=label)
    for i, c in enumerate(configs):
        pts = [r.get(key) for r in runs if r["config"] == c and r.get(key) is not None]
        ax.scatter([i + offset] * len(pts), pts, s=9, color=INK, zorder=3, linewidths=0)
    ax.set_xticks(list(xs))
    ax.set_xticklabels(labels or configs)


def e1():
    d = data("e1")
    if not d:
        return
    runs, means = d
    fig, axs = plt.subplots(1, 3, figsize=(7.2, 1.95))
    load = ["hot-u50", "hot-u200", "hot-u500"]
    bars(axs[0], load, runs, means, "reserved_rps", C1, ["50", "200", "500"], -0.2, 0.4, "reserved/s")
    bars(axs[0], load, runs, means, "conflict_pct", C2, ["50", "200", "500"], 0.2, 0.4, "conflict %")
    axs[0].set_xlabel("users (2 req/s each)")
    axs[0].set_title("Load (hot spot)", fontsize=9, loc="left")
    axs[0].set_ylim(0, 125)
    axs[0].legend(frameon=False, fontsize=7, ncol=2, loc="upper left")
    pol = ["retry-none", "retry-nobackoff", "retry-jitter"]
    lab = ["1 attempt", "no backoff", "full jitter"]
    bars(axs[1], pol, runs, means, "reserved_rps", C3, lab)
    axs[1].set_title("Reserved/s by retry policy", fontsize=9, loc="left")
    bars(axs[2], pol, runs, means, "all_p99_ms", C1, lab)
    axs[2].set_title("p99 latency (ms)", fontsize=9, loc="left")
    for ax in axs[1:]:
        ax.tick_params(axis="x", labelsize=7.5)
    save(fig, "e1_contention")


def e2():
    d = data("e2")
    if not d:
        return
    runs, means = d
    cfg = ["cross-0", "cross-25", "cross-50", "cross-75"]
    lab = ["0%", "25%", "50%", "75%"]
    fig, axs = plt.subplots(1, 2, figsize=(7.2, 2.0))
    for key, color, name, off in (("single_p50_ms", C1, "single-shard p50", -0.2), ("cross_p50_ms", C2, "cross-shard p50", 0.2)):
        bars(axs[0], cfg, runs, means, key, color, lab, off, 0.4, name)
    axs[0].set_ylabel("latency (ms, server)")
    axs[0].set_xlabel("cross-shard request share")
    axs[0].legend(frameon=False, fontsize=8)
    axs[0].set_title("Median latency by path type", fontsize=9, loc="left")
    bars(axs[1], cfg, runs, means, "all_p99_ms", C1, lab, -0.2, 0.4, "p99 all (ms)")
    bars(axs[1], cfg, runs, means, "reserved_rps", C3, lab, 0.2, 0.4, "reserved/s")
    axs[1].set_xlabel("cross-shard request share")
    axs[1].legend(frameon=False, fontsize=8)
    axs[1].set_title("Tail latency and goodput", fontsize=9, loc="left")
    save(fig, "e2_2pc_cost")


def e3():
    d = data("e3")
    if not d:
        return
    runs, means = d
    cfg = ["scattered", "neighbor"]
    fig, axs = plt.subplots(1, 3, figsize=(7.2, 1.75))
    bars(axs[0], cfg, runs, means, "cross_share_pct", C2)
    axs[0].set_title("requests needing 2PC (%)", fontsize=9, loc="left")
    bars(axs[1], cfg, runs, means, "all_p50_ms", C1)
    axs[1].set_title("p50 latency (ms)", fontsize=9, loc="left")
    bars(axs[2], cfg, runs, means, "all_p99_ms", C1)
    axs[2].set_title("p99 latency (ms)", fontsize=9, loc="left")
    save(fig, "e3_placement")


def e4():
    d = data("e4")
    if not d:
        return
    runs, means = d
    cfg = ["s1-c1", "s2-c2", "s4-c2"]
    lab = ["1 shard\n1 coord", "2 shards\n2 coords", "4 shards\n2 coords"]
    fig, axs = plt.subplots(1, 2, figsize=(7.2, 2.0))
    bars(axs[0], cfg, runs, means, "throughput_rps", C1, lab, -0.2, 0.4, "answered/s")
    bars(axs[0], cfg, runs, means, "reserved_rps", C3, lab, 0.2, 0.4, "reserved/s")
    axs[0].legend(frameon=False, fontsize=8)
    axs[0].set_title("Throughput (server)", fontsize=9, loc="left")
    bars(axs[1], cfg, runs, means, "all_p50_ms", C1, lab, -0.2, 0.4, "p50 ms")
    bars(axs[1], cfg, runs, means, "all_p99_ms", C2, lab, 0.2, 0.4, "p99 ms")
    axs[1].set_ylim(0, 6500)
    axs[1].legend(frameon=False, fontsize=8, ncol=2, loc="upper right")
    axs[1].set_title("Latency (server)", fontsize=9, loc="left")
    save(fig, "e4_scaling")


def e5():
    raw = ROOT / "raw" / "e5"
    pts = {}
    for point in ("prepare", "decision"):
        for p in sorted((raw / f"local-{point}").glob("run*/result.json")):
            pts.setdefault(point, []).append(json.loads(p.read_text()))
    if not pts:
        return
    fig, ax = plt.subplots(figsize=(3.4, 2.0))
    for i, point in enumerate(("prepare", "decision")):
        vals = [r["time_to_resolve_ms"] / 1000 for r in pts.get(point, []) if r.get("time_to_resolve_ms") is not None]
        if not vals:
            continue
        ax.bar(i, sum(vals) / len(vals), width=0.6, color=[C2, C1][i], alpha=0.85)
        ax.scatter([i] * len(vals), vals, s=9, color=INK, zorder=3)
    ax.set_xticks([0, 1])
    ax.set_xticklabels(["crash after PREPARE", "crash after decision"])
    ax.set_ylabel("seconds until resolved")
    ax.set_title("Recovery of in-doubt transactions", fontsize=9, loc="left")
    save(fig, "e5_recovery")


if __name__ == "__main__":
    for f in (e1, e2, e3, e4, e5):
        f()
