# E4: scaling with shards

**Question.** How do throughput and latency change with 1 / 2 / 4 shards
(1 / 2 / 2 coordinators) under the same high offered load?

**Hypothesis.**
- One shard on 0.5 vCPU saturates first, so its latency is highest.
- Adding shards spreads the row writes and should raise the sustainable throughput.
- More shards also mean more cross-shard paths, so the gain is less than linear.

**Setup.** AWS:
- Neighbor placement, `CROSS_REGION_RATIO=0.25`.
- 300 users × 2 req/s = 600 req/s offered.
- All four shard databases stay up; the routing table decides how many are used.
- 3 runs × 60 s per setup.

Run: `TARGET=aws experiments/e4/run.sh`.

**Outcome.** Confirmed: throughput grows with shards, and sublinearly (mean of 3 runs each, 300 closed-loop users).
- Answered/s: 190 / 290 / 422.
- Reserved/s: 102 / 131 / 165.
- p50: 1,831 / 227 / 105 ms.
- p99 stayed above 4 s in all setups (4,934 / 4,815 / 4,240 ms). We did not diagnose this tail.
- The checker found 0 violations in 9/9 runs.
Data: `results.csv`, `../raw/e4/`.
