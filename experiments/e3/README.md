# E3: placement (scattered vs neighbor)

**Question.** With the same workload (25% of destinations in another region),
how much does the region-to-shard map change how many requests need 2PC, and
their latency?

**Hypothesis.**
- `neighbor` keeps adjacent regions on the same shard: 15 adjacent region pairs cross shards, against 31 for `scattered`. Fewer paths should therefore touch two shards, so the 2PC share and the median latency should both drop.

**Setup.** AWS:
- 4 shards, 2 coordinators.
- 100 users × 2 req/s, `CROSS_REGION_RATIO=0.25`.
- 3 runs × 60 s per placement.

Run: `TARGET=aws experiments/e3/run.sh`.

**Outcome.** Confirmed for the 2PC share; the latency effect was small (mean of 3 runs each).
- Requests needing 2PC: 25.1% (scattered) vs 19.6% (neighbor), close to the 19.7% the row geometry predicts.
- p50: 90 vs 86 ms. p99: 292 vs 282 ms. These differences are within the run-to-run spread.
- Reserved/s: 106.6 vs 108.6.
- The checker found 0 violations in 6/6 runs.
Data: `results.csv`, `../raw/e3/`.
