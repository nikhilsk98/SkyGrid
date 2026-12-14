"""Turns per-run summary.json files into one row per run plus per-config means."""
from __future__ import annotations

import csv
import json
import statistics
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def flat(s: dict) -> dict:
    srv = s["server"]
    req, lat, tpc, ret = srv["requests"], srv["latency"], srv["twopc"], srv["retries"]
    total = sum(req.values()) or 0.0
    out = {
        "config": s["config"], "run": s["run"], "target": s["target"], "shards": s["shards"],
        "placement": s["placement"], "users": s["users"], "offered_rps": s["offered_rps"],
        "throughput_rps": srv["throughput_rps"], "reserved_rps": srv["reserved_rps"],
        "requests": total, "reserved": req.get("reserved", 0.0), "conflict": req.get("conflict", 0.0),
        "unavailable": req.get("unavailable", 0.0), "invalid": req.get("invalid", 0.0),
        "conflict_pct": 100 * req.get("conflict", 0.0) / total if total else None,
        "unavailable_pct": 100 * req.get("unavailable", 0.0) / total if total else None,
        "twopc_commit": tpc.get("commit", 0.0), "twopc_abort": tpc.get("abort", 0.0),
        "retries_lock_timeout": ret.get("lock_timeout", 0.0), "retries_unique": ret.get("unique_violation", 0.0),
        "retries_shard_error": ret.get("shard_error", 0.0),
        "retries_per_request": sum(ret.values()) / total if total else None,
        "cross_share_pct": 100 * (lat.get("cross_count") or 0) / (lat.get("all_count") or 1),
        "checker_ok": s["checker"]["ok"], "violations": violations(s),
        "checked_flights": s["checker"]["summary"].get("counts", {}).get("flights"),
        "checked_reservations": s["checker"]["summary"].get("counts", {}).get("reservations"),
        "checked_commit_txns": s["checker"]["summary"].get("counts", {}).get("commit_txns"),
    }
    for k, v in lat.items():
        if k.endswith("_ms"):
            out[k] = v
    for k, v in sorted(srv.get("shard_txns", {}).items()):
        out[f"shard{k}_txns"] = v
    client = s.get("client_outcomes", {})
    out["client_requests"] = sum(client.values())
    out["client_other_errors"] = sum(v for k, v in client.items() if k.split("|")[1] not in ("200", "409", "503"))
    inj = Path(s.get("_dir", "")) / "injection.json"
    if inj.exists():
        out.update({f"inj_{k}": v for k, v in json.loads(inj.read_text()).items() if not isinstance(v, str)})
    return out


def violations(s: dict) -> int:
    """Total violations from the run's checker.json (sum over every kind)."""
    p = Path(s.get("_dir", "")) / "checker.json"
    if p.exists():
        return sum(int(v.get("count", 0)) for v in json.loads(p.read_text()).get("violations") or [])
    return 0 if s["checker"]["ok"] else -1


def load(exp: str, raw: Path | None = None) -> list[dict]:
    raw = raw or ROOT / "raw"
    rows = []
    for p in sorted((raw / exp).glob("*/run*/summary.json")):
        s = json.loads(p.read_text())
        s["_dir"] = str(p.parent)
        rows.append(flat(s))
    return rows


def mean_rows(rows: list[dict]) -> list[dict]:
    by: dict[str, list[dict]] = {}
    for r in rows:
        by.setdefault(r["config"], []).append(r)
    out = []
    for name, rs in by.items():
        m = {"config": name, "runs": len(rs)}
        for k in rs[0]:
            vals = [r[k] for r in rs if isinstance(r.get(k), (int, float)) and not isinstance(r.get(k), bool)]
            if k in ("config", "run") or not vals:
                continue
            m[k] = statistics.fmean(vals)
            if len(vals) > 1:
                m[k + "_sd"] = statistics.stdev(vals)
        m["checker_ok_all"] = all(r["checker_ok"] for r in rs)
        m["violations_total"] = sum(r["violations"] for r in rs)
        out.append(m)
    return out


def write_csv(path: Path, rows: list[dict]) -> None:
    keys: list[str] = []
    for r in rows:
        keys += [k for k in r if k not in keys]
    with open(path, "w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=keys)
        w.writeheader()
        w.writerows(rows)


def analyze(exp: str, raw: Path | None = None) -> list[dict]:
    rows = load(exp, raw)
    if not rows:
        print(f"{exp}: no runs found", file=sys.stderr)
        return []
    means = mean_rows(rows)
    d = ROOT / exp
    write_csv(d / "runs.csv", rows)
    write_csv(d / "results.csv", means)
    (d / "results.json").write_text(json.dumps({"runs": rows, "means": means}, indent=1))
    for m in means:
        print(f"{exp} {m['config']:>22}: thr={m.get('throughput_rps', 0):7.1f} rps  reserved={m.get('reserved_rps', 0):6.1f}/s  "
              f"conflict%={m.get('conflict_pct') or 0:5.1f}  p50={m.get('all_p50_ms') or 0:6.1f}ms  "
              f"p99={m.get('all_p99_ms') or 0:7.1f}ms  checker_ok={m['checker_ok_all']}")
    return means
