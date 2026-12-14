# E2: cost of two-phase commit

**Question.** How much latency and goodput does 2PC cost as the share of
cross-shard requests grows from 0 to 75%?

**Hypothesis.**
- Cross-shard requests pay at least one extra round of messages (PREPARE on every participant, the decision insert on the metadata DB, then COMMIT PREPARED), so their median latency should be roughly 2-3× the single-shard median.
- The overall p99 should rise with the cross-shard share.
- With offered load well below capacity, goodput should change little.

**Setup.** AWS:
- 4 shard tasks plus metadata, 2 coordinators behind the ALB, scattered placement.
- Locust from the laptop: 100 users × 2 req/s = 200 req/s offered, uniform origins.
- `CROSS_SHARD_RATIO` = 0, 0.25, 0.5, 0.75.
- 3 runs × 60 s each.

Run: `TARGET=aws experiments/e2/run.sh`.

**Outcome.** Hypothesis confirmed for latency, and the goodput cost was larger than expected (mean of 3 runs each).
- Median latency of cross-shard requests was 165 / 242 / 181 ms at 25 / 50 / 75%, against 63 / 61 / 51 ms for single-shard requests.
- Overall p99 went from 193 ms at 0% to 501 ms at 75%.
- Reserved/s fell from 138 to 57 at the same 200 req/s offered, and the conflict share rose from 30.9% to 71.3%.
- Long cross-shard paths collide more, and any collision aborts the whole 2PC attempt: aborted attempts outnumbered commits 16-26×.
- The checker found 0 violations in 12/12 runs.
Data: `results.csv`, `runs.csv`, `../raw/e2/`.
