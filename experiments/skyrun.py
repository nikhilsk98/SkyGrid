"""Shared experiment runner: one repetition = reset -> seed -> Locust -> drain
-> checker, then Prometheus queries over the measurement window.

Server-side numbers (Prometheus, scraped from the coordinators and the
recovery service) are the primary source; Locust's CSV stats are kept as a
secondary, client-side view (on AWS they include the laptop-to-ALB round trip).

TARGET=local: coordinators run on this machine (started by the runner),
                databases in docker compose, chores through bin/ops.
TARGET=aws:   the deploy from infra/scripts/deploy.sh; chores through the ops
                service, load through the ALB.
"""

from __future__ import annotations

import glob
import json
import os
import shutil
import signal
import subprocess
import sys
import time
import urllib.parse
import urllib.request
import zlib
from pathlib import Path

import yaml

REPO = Path(__file__).resolve().parent.parent
RAW = REPO / "experiments" / "raw"
STATE = REPO / "infra" / "state"
PROM = os.environ.get("PROM_URL", "http://localhost:9090")
VENV_BIN = Path(sys.executable).parent
TARGET = os.environ.get("TARGET", "local")
LOCAL_PORTS = [8081, 8082]


def log(msg: str) -> None:
    print(time.strftime("%H:%M:%S"), msg, flush=True)


def load_config(exp_dir: Path) -> dict:
    with open(exp_dir / "config.yaml") as f:
        return yaml.safe_load(f)


# ---------------------------------------------------------------- chores --

def ops(cmd: str, **params) -> dict:
    """reset | seed(shards, placement) | check | migrate, on the current target."""
    if TARGET == "aws":
        url = (STATE / "ops_url").read_text().strip()
        method = "GET" if cmd == "check" else "POST"
        q = urllib.parse.urlencode(params)
        req = urllib.request.Request(f"{url}/{cmd}" + (f"?{q}" if q else ""), method=method)
        with urllib.request.urlopen(req, timeout=120) as r:
            return json.load(r)
    args = [str(REPO / "bin" / "ops"), cmd]
    for k, v in params.items():
        args += [f"-{k}", str(v)]
    p = subprocess.run(args, cwd=REPO, capture_output=True, text=True, timeout=120)
    if p.returncode not in (0, 1) or not p.stdout.strip():
        raise RuntimeError(f"ops {cmd} failed: {p.stderr.strip()[-400:]}")
    return json.loads(p.stdout)


# ------------------------------------------------- local coordinators --

class LocalStack:
    """Starts N local coordinators (ports 8081..) and one recovery service."""

    def __init__(self, coordinators: int = 1, env: dict | None = None, recovery: bool = True):
        self.n, self.env, self.recovery = coordinators, env or {}, recovery
        self.procs: list[subprocess.Popen] = []

    def __enter__(self):
        logs = REPO / "experiments" / "raw" / "_logs"
        logs.mkdir(parents=True, exist_ok=True)
        for i in range(self.n):
            env = dict(os.environ, **{k: str(v) for k, v in self.env.items()})
            env["SKYGRID_COORDINATOR_LISTEN_ADDR"] = f":{LOCAL_PORTS[i]}"
            env["SKYGRID_COORDINATOR_ID"] = f"local-{i + 1}"
            self.procs.append(subprocess.Popen([str(REPO / "bin" / "coordinator")], cwd=REPO, env=env,
                                               stdout=subprocess.DEVNULL,
                                               stderr=open(logs / f"coordinator-{i + 1}.log", "a")))
        if self.recovery:
            self.procs.append(subprocess.Popen([str(REPO / "bin" / "recovery"), "-metrics-addr", ":9101"], cwd=REPO,
                                               stdout=subprocess.DEVNULL,
                                               stderr=open(logs / "recovery.log", "a")))
        for i in range(self.n):
            wait_http(f"http://localhost:{LOCAL_PORTS[i]}/health", 30)
        return self

    def __exit__(self, *exc):
        for p in self.procs:
            p.send_signal(signal.SIGTERM)
        for p in self.procs:
            try:
                p.wait(timeout=10)
            except subprocess.TimeoutExpired:
                p.kill()
        return False


def wait_http(url: str, timeout_s: float) -> None:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=2) as r:
                if r.status == 200:
                    return
        except Exception:
            time.sleep(0.5)
    raise RuntimeError(f"{url} not healthy after {timeout_s}s")


def base_url() -> str:
    if TARGET == "aws":
        return (STATE / "alb_url").read_text().strip()
    return f"http://localhost:{LOCAL_PORTS[0]}"


# ----------------------------------------------------------- prometheus --

def prom_query(expr: str, at: float) -> list[dict]:
    q = urllib.parse.urlencode({"query": expr, "time": f"{at:.3f}"})
    with urllib.request.urlopen(f"{PROM}/api/v1/query?{q}", timeout=30) as r:
        body = json.load(r)
    if body.get("status") != "success":
        raise RuntimeError(f"prometheus: {body}")
    return body["data"]["result"]


def prom_by(expr: str, label: str, at: float) -> dict:
    return {s["metric"].get(label, ""): float(s["value"][1]) for s in prom_query(expr, at)}


def prom_scalar(expr: str, at: float) -> float | None:
    res = prom_query(expr, at)
    if not res:
        return None
    v = float(res[0]["value"][1])
    return None if v != v else v  # NaN -> None


def server_metrics(t0: float, t1: float) -> dict:
    """Counts and latency quantiles over [t0, t1] from the coordinators' metrics."""
    env = 'env="%s"' % ("aws" if TARGET == "aws" else "local")
    w = f"{max(1, int(round(t1 - t0)))}s"
    m: dict = {"window_s": t1 - t0}
    m["requests"] = prom_by(f'sum by (result) (increase(skygrid_reserve_requests_total{{{env}}}[{w}]))', "result", t1)
    m["twopc"] = prom_by(f'sum by (outcome) (increase(skygrid_2pc_total{{{env}}}[{w}]))', "outcome", t1)
    m["retries"] = prom_by(f'sum by (reason) (increase(skygrid_retries_total{{{env}}}[{w}]))', "reason", t1)
    m["shard_txns"] = prom_by(f'sum by (shard) (increase(skygrid_shard_txns_total{{{env}}}[{w}]))', "shard", t1)
    m["recovery_actions"] = prom_by(f'sum by (action) (increase(skygrid_recovery_actions_total{{{env}}}[{w}]))', "action", t1)
    lat = {}
    for kind, sel in (("all", ""), ("single", ',cross_shard="false"'), ("cross", ',cross_shard="true"')):
        for q in (0.5, 0.95, 0.99):
            v = prom_scalar(f'histogram_quantile({q}, sum by (le) (increase(skygrid_reserve_latency_seconds_bucket{{{env}{sel}}}[{w}])))', t1)
            lat[f"{kind}_p{int(q * 100)}_ms"] = None if v is None else v * 1000
        n = prom_scalar(f'sum(increase(skygrid_reserve_latency_seconds_count{{{env}{sel}}}[{w}]))', t1)
        lat[f"{kind}_count"] = n
    m["latency"] = lat
    total = sum(m["requests"].values())
    m["throughput_rps"] = total / (t1 - t0) if t1 > t0 else None
    m["reserved_rps"] = m["requests"].get("reserved", 0) / (t1 - t0) if t1 > t0 else None
    return m


# --------------------------------------------------------------- locust --

def run_locust(out: Path, users: int, rate_per_user: float, seconds: int, env: dict) -> None:
    out.mkdir(parents=True, exist_ok=True)
    e = dict(os.environ, **{k: str(v) for k, v in env.items()})
    e["OUTCOMES_DIR"] = str(out)
    spawn = max(1, users // 2)  # all users up within ~2 s
    cmd = [str(VENV_BIN / "locust"), "-f", str(REPO / "loadtest" / "locustfile.py"), "--headless",
           "-u", str(users), "-r", str(spawn), "-t", f"{seconds}s", "--host", base_url(),
           "--csv", str(out / "locust"), "--html", str(out / "locust.html"),
           "--only-summary", "--stop-timeout", "5", "--processes", os.environ.get("LOCUST_PROCESSES", "-1")]
    e["RATE_PER_USER"] = str(rate_per_user)
    with open(out / "locust.log", "w") as f:
        subprocess.run(cmd, cwd=REPO, env=e, stdout=f, stderr=subprocess.STDOUT, timeout=seconds + 120)


def merge_outcomes(out: Path) -> dict:
    total: dict = {}
    for p in glob.glob(str(out / "outcomes-*.json")):
        with open(p) as f:
            for k, v in json.load(f).items():
                total[k] = total.get(k, 0) + v
    return total


# ----------------------------------------------------------- repetition --

def repetition(exp: str, config_name: str, k: int, *, shards: int, placement: str, users: int,
               rate_per_user: float, warmup_s: int, run_s: int, locust_env: dict,
               during=None) -> dict:
    """One repetition. `during(t_start)` runs in a thread while Locust runs."""
    import threading
    out = RAW / exp / config_name / f"run{k}"
    if out.exists():
        shutil.rmtree(out)
    out.mkdir(parents=True)
    reset = ops("reset")
    seeded = ops("seed", shards=shards, placement=placement)
    time.sleep(2.5)  # coordinators reload the routing table every second
    env = {"SHARDS": shards, "PLACEMENT": placement, "SEED": 1000 * k + zlib.crc32(config_name.encode()) % 1000, **locust_env}
    t_start = time.time()
    th = None
    if during:
        th = threading.Thread(target=during, args=(t_start, out), daemon=True)
        th.start()
    run_locust(out, users, rate_per_user, warmup_s + run_s, env)
    t_end = time.time()
    if th:
        th.join(timeout=120)
    time.sleep(3)  # drain in-flight requests and one more scrape
    t0, t1 = t_start + warmup_s, min(t_end, t_start + warmup_s + run_s)
    time.sleep(6)  # let Prometheus scrape the final counters (5 s interval)
    check = ops("check")
    metrics = server_metrics(t0, t1)
    summary = {
        "experiment": exp, "config": config_name, "run": k, "target": TARGET,
        "shards": shards, "placement": placement, "users": users, "rate_per_user": rate_per_user,
        "offered_rps": users * rate_per_user, "warmup_s": warmup_s, "run_s": run_s,
        "locust_env": {kk: str(v) for kk, v in locust_env.items()},
        "window": [t0, t1], "reset": reset, "seed": seeded,
        "server": metrics, "client_outcomes": merge_outcomes(out),
        "checker": {"ok": check.get("ok"),
                    "violation_count": sum(int(v.get("count", 0)) for v in check.get("violations") or []),
                    "summary": {kk: v for kk, v in check.items() if kk not in ("violations",)}},
    }
    with open(out / "checker.json", "w") as f:
        json.dump(check, f, indent=1)
    with open(out / "summary.json", "w") as f:
        json.dump(summary, f, indent=1)
    r = metrics["requests"]
    log(f"{exp}/{config_name}/run{k}: thr={metrics['throughput_rps'] or 0:.1f} rps reserved={r.get('reserved', 0):.0f} "
        f"conflict={r.get('conflict', 0):.0f} unavailable={r.get('unavailable', 0):.0f} "
        f"p50={metrics['latency']['all_p50_ms']} p99={metrics['latency']['all_p99_ms']} checker_ok={check.get('ok')}")
    return summary
