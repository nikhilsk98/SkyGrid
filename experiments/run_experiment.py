"""Runs every configuration of one experiment, REPS repetitions each.

    TARGET=local|aws REPS=3 RUN_S=60 WARMUP_S=10 python experiments/run_experiment.py e2 [config ...]

Configurations come from experiments/<exp>/config.yaml. Results land in
experiments/raw/<exp>/<config>/run<k>/ (summary.json, checker.json, Locust
CSV/HTML). DRY=1 shortens runs to 20 s for a dry run (results go to raw-dry/).
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
import time
from pathlib import Path

import skyrun
from skyrun import TARGET, log

REPS = int(os.environ.get("REPS", "3"))
DRY = os.environ.get("DRY") == "1"
RUN_S = int(os.environ.get("RUN_S", "20" if DRY else "60"))
WARMUP_S = int(os.environ.get("WARMUP_S", "5" if DRY else "10"))
if DRY:
    skyrun.RAW = skyrun.REPO / "experiments" / "raw-dry"


def aws(*args: str) -> str:
    return subprocess.run(["aws", *args], check=True, capture_output=True, text=True,
                          env=dict(os.environ, AWS_PAGER="")).stdout.strip()


def aws_set_coordinators(n: int) -> None:
    """Scale the coordinator service and wait until n targets are healthy."""
    aws("ecs", "update-service", "--cluster", "skygrid", "--service", "skygrid-coordinator", "--desired-count", str(n))
    aws("ecs", "wait", "services-stable", "--cluster", "skygrid", "--services", "skygrid-coordinator")
    tg = aws("elbv2", "describe-target-groups", "--names", "skygrid-coord", "--query", "TargetGroups[0].TargetGroupArn", "--output", "text")
    for _ in range(60):
        states = aws("elbv2", "describe-target-health", "--target-group-arn", tg,
                     "--query", "TargetHealthDescriptions[].TargetHealth.State", "--output", "text").split()
        if states.count("healthy") == n and len(states) == n:
            break
        time.sleep(3)
    subprocess.run([str(skyrun.REPO / "infra" / "scripts" / "targets.sh"), "once"], check=True)
    time.sleep(20)  # file_sd refresh (15 s) plus one scrape of the new targets


def stop_one_coordinator(delay_s: float):
    """E5 on AWS: stop one coordinator task `delay_s` after load starts and
    record how long until the service is back to full strength."""
    def hook(t_start: float, out: Path) -> None:
        time.sleep(max(0.0, t_start + delay_s - time.time()))
        task = aws("ecs", "list-tasks", "--cluster", "skygrid", "--service-name", "skygrid-coordinator",
                   "--desired-status", "RUNNING", "--query", "taskArns[0]", "--output", "text")
        t_stop = time.time()
        aws("ecs", "stop-task", "--cluster", "skygrid", "--task", task, "--reason", "E5 failure injection")
        tg = aws("elbv2", "describe-target-groups", "--names", "skygrid-coord", "--query", "TargetGroups[0].TargetGroupArn", "--output", "text")
        want = int(aws("ecs", "describe-services", "--cluster", "skygrid", "--services", "skygrid-coordinator",
                       "--query", "services[0].desiredCount", "--output", "text"))
        t_ready = None
        while time.time() - t_stop < 240:
            states = aws("elbv2", "describe-target-health", "--target-group-arn", tg,
                         "--query", "TargetHealthDescriptions[].TargetHealth.State", "--output", "text").split()
            if states.count("healthy") >= want and time.time() - t_stop > 10:
                t_ready = time.time()
                break
            time.sleep(2)
        subprocess.run([str(skyrun.REPO / "infra" / "scripts" / "targets.sh"), "once"], check=False)
        with open(out / "injection.json", "w") as f:
            json.dump({"stopped_task": task.rsplit("/", 1)[-1], "t_stop": t_stop, "t_full_strength": t_ready,
                       "seconds_to_full_strength": None if t_ready is None else t_ready - t_stop}, f, indent=1)
    return hook


def main() -> int:
    exp = sys.argv[1]
    only = set(sys.argv[2:])
    cfg = skyrun.load_config(skyrun.REPO / "experiments" / exp)
    log(f"{exp}: target={TARGET} reps={REPS} run={RUN_S}s warmup={WARMUP_S}s")
    for c in cfg["configs"]:
        name = c["name"]
        if only and name not in only:
            continue
        coords = int(c.get("coordinators", 1))
        kwargs = dict(shards=int(c.get("shards", 4)), placement=c.get("placement", "scattered"),
                      users=int(c["users"]), rate_per_user=float(c.get("rate_per_user", 1.0)),
                      warmup_s=WARMUP_S, run_s=RUN_S, locust_env=c.get("locust_env", {}))
        hook = None
        if c.get("inject") == "stop_coordinator":
            hook = stop_one_coordinator(WARMUP_S + float(c.get("inject_after_s", 20)))
        if TARGET == "aws":
            aws_set_coordinators(coords)
            for k in range(1, REPS + 1):
                skyrun.repetition(exp, name, k, during=hook, **kwargs)
                if hook:  # wait until the replacement task is healthy again
                    aws_set_coordinators(coords)
        else:
            for k in range(1, REPS + 1):
                with skyrun.LocalStack(coordinators=coords, env=c.get("coordinator_env", {})):
                    skyrun.repetition(exp, name, k, during=hook, **kwargs)
    return 0


if __name__ == "__main__":
    sys.exit(main())
