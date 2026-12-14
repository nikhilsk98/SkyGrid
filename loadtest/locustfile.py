"""SkyGrid load test: the simulator's workload, driven by Locust.

Mirrors internal/sim/workload.go: uniform origin cell, destination in the
same region or (with probability CROSS_REGION_RATIO) another region; in
cross-shard mode (CROSS_SHARD_RATIO set) the path crosses shards with that
probability under the PLACEMENT/SHARDS routing map, otherwise it stays in the
origin region; in hot-spot mode 80% of destinations land in region 12.
start_slot = current slot + LEAD_SLOTS. Each user sends RATE_PER_USER
requests per second (constant_throughput), so offered load = users x rate.

Request names: reserve:single, reserve:cross, reserve:hot. 409 (conflict)
and 503 (shard or decision log unavailable) are expected outcomes: they are
marked successful in Locust's stats and counted per category in
OUTCOMES_DIR/outcomes-<pid>.json, which the experiment runner sums.

Environment: SEED, DRONES (500), CROSS_REGION_RATIO (0.25), CROSS_SHARD_RATIO
(unset = off), HOT_SPOT (0/1), SHARDS (4), PLACEMENT (scattered|neighbor),
LEAD_SLOTS (5), RATE_PER_USER (1.0), OUTCOMES_DIR (.)
"""

import json
import os
import random
import threading
import time
from collections import Counter

from locust import FastHttpUser, constant_throughput, events, task

WIDTH, HEIGHT, REGION_COLS, REGION_ROWS = 100, 100, 5, 4
REGION_W, REGION_H = WIDTH // REGION_COLS, HEIGHT // REGION_ROWS
REGIONS = REGION_COLS * REGION_ROWS
HOT_REGION, HOT_FRACTION = 12, 0.8
SLOT_MS = 1000
CROSS_SHARD_TRIES = 50

SEED = int(os.environ.get("SEED", "1"))
DRONES = int(os.environ.get("DRONES", "500"))
CROSS_REGION_RATIO = float(os.environ.get("CROSS_REGION_RATIO", "0.25"))
CROSS_SHARD_RATIO = os.environ.get("CROSS_SHARD_RATIO")
HOT_SPOT = os.environ.get("HOT_SPOT", "0") in ("1", "true", "yes")
SHARDS = int(os.environ.get("SHARDS", "4"))
PLACEMENT = os.environ.get("PLACEMENT", "scattered")
LEAD_SLOTS = int(os.environ.get("LEAD_SLOTS", "5"))
RATE_PER_USER = float(os.environ.get("RATE_PER_USER", "1.0"))
OUTCOMES_DIR = os.environ.get("OUTCOMES_DIR", ".")


def shard_of_region(placement, regions, shards):
    """Same maps as internal/placement: scattered r % N, neighbor r*N // R."""
    if placement == "scattered":
        return [r % shards for r in range(regions)]
    if placement == "neighbor":
        return [r * shards // regions for r in range(regions)]
    raise ValueError(f"unknown placement {placement!r}")


SHARD_OF = shard_of_region(PLACEMENT, REGIONS, SHARDS)


def region_of(x, y):
    return (y // REGION_H) * REGION_COLS + x // REGION_W


def path_regions(fx, fy, tx, ty):
    """Regions touched by the L path (x leg first, then y), as in grid.Path."""
    seen = {region_of(fx, fy)}
    x, y = fx, fy
    dx = (tx > fx) - (tx < fx)
    dy = (ty > fy) - (ty < fy)
    while x != tx:
        x += dx
        seen.add(region_of(x, y))
    while y != ty:
        y += dy
        seen.add(region_of(x, y))
    return seen


def path_shards(fx, fy, tx, ty):
    return {SHARD_OF[r] for r in path_regions(fx, fy, tx, ty)}


class Workload:
    def __init__(self, seed):
        self.rng = random.Random(seed)

    def uniform_cell(self):
        return self.rng.randrange(WIDTH), self.rng.randrange(HEIGHT)

    def cell_in(self, r):
        x0, y0 = (r % REGION_COLS) * REGION_W, (r // REGION_COLS) * REGION_H
        return x0 + self.rng.randrange(REGION_W), y0 + self.rng.randrange(REGION_H)

    def other_region(self, r):
        o = self.rng.randrange(REGIONS - 1)
        return o + 1 if o >= r else o

    def cross_shard_to(self, fx, fy):
        to = (fx, fy)
        for _ in range(CROSS_SHARD_TRIES):
            to = self.uniform_cell()
            if len(path_shards(fx, fy, *to)) > 1:
                return to
        return to

    def next(self):
        """Returns (drone, from, to, hot)."""
        drone = 1 + self.rng.randrange(DRONES)
        fx, fy = self.uniform_cell()
        fr = region_of(fx, fy)
        if HOT_SPOT and self.rng.random() < HOT_FRACTION:
            return drone, (fx, fy), self.cell_in(HOT_REGION), True
        if CROSS_SHARD_RATIO is not None:
            if self.rng.random() < float(CROSS_SHARD_RATIO):
                return drone, (fx, fy), self.cross_shard_to(fx, fy), False
            return drone, (fx, fy), self.cell_in(fr), False
        if self.rng.random() < CROSS_REGION_RATIO:
            return drone, (fx, fy), self.cell_in(self.other_region(fr)), False
        return drone, (fx, fy), self.cell_in(fr), False


OUTCOMES = Counter()
_lock = threading.Lock()
_user_seq = 0


def _next_user_seed():
    global _user_seq
    with _lock:
        _user_seq += 1
        return SEED * 1_000_003 + os.getpid() * 1009 + _user_seq


class Drone(FastHttpUser):
    wait_time = constant_throughput(RATE_PER_USER)

    def on_start(self):
        self.workload = Workload(_next_user_seed())

    @task
    def reserve(self):
        drone, frm, to, hot = self.workload.next()
        cross = len(path_shards(*frm, *to)) > 1
        name = "reserve:hot" if hot else ("reserve:cross" if cross else "reserve:single")
        slot = int(time.time() * 1000) // SLOT_MS + LEAD_SLOTS
        body = {"drone_id": drone, "from": {"x": frm[0], "y": frm[1]},
                "to": {"x": to[0], "y": to[1]}, "start_slot": slot}
        with self.client.post("/reserve", json=body, name=name, catch_response=True) as resp:
            code = resp.status_code
            with _lock:
                OUTCOMES[f"{name}|{code}"] += 1
            if code in (200, 409, 503):
                resp.success()
            else:
                resp.failure(f"HTTP {code}")


@events.test_stop.add_listener
def _write_outcomes(environment, **_kw):
    os.makedirs(OUTCOMES_DIR, exist_ok=True)
    path = os.path.join(OUTCOMES_DIR, f"outcomes-{os.getpid()}.json")
    with _lock, open(path, "w") as f:
        json.dump(dict(OUTCOMES), f, indent=1, sort_keys=True)
