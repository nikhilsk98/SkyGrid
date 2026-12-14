# E1: correctness under contention, and the retry policy

**Question.** Under a hot spot (80% of destinations in region 12), does SkyGrid
ever double-book a cell, and how do the retry policies compare?

**Hypothesis.**
- Zero checker violations at every load: the shard primary key on `(cell_id, time_slot)` plus 2PC make double booking impossible, so more contention only means more conflicts (409).
- `max_attempts=1` has the lowest latency but the most 409s.
- Immediate retries ("no backoff") hit the same hot cells again while their lock holders are still in flight, so they cost more lock timeouts than full jitter.
- Full jitter reserves the most with a bounded p99.

**Setup.** Local, docker compose:
- 4 Postgres shards, scattered placement, 1 coordinator, recovery running.
- Locust: 50 / 200 / 500 users at 2 req/s each with hot spot on.
- Retry policies at 200 users: `max_attempts=1`, `backoff_base_ms=0` (no backoff) and the default full jitter (5 attempts, 10 to 200 ms).
- 3 runs × 60 s after a 10 s warm-up.

Run: `TARGET=local experiments/e1/run.sh`.

**Outcome.** Mean of 3 runs per configuration:
- hot-u200: answered 400/s, reserved 70/s, conflicts 82.5%, retries/request 3.57, p50 236 ms, p99 436 ms, violations 0
- hot-u50: answered 100/s, reserved 31/s, conflicts 68.8%, retries/request 3.16, p50 97 ms, p99 195 ms, violations 0
- hot-u500: answered 682/s, reserved 91/s, conflicts 86.6%, retries/request 3.68, p50 744 ms, p99 1,283 ms, violations 0
- retry-jitter: answered 400/s, reserved 70/s, conflicts 82.4%, retries/request 3.56, p50 235 ms, p99 411 ms, violations 0
- retry-nobackoff: answered 400/s, reserved 69/s, conflicts 82.7%, retries/request 3.56, p50 234 ms, p99 338 ms, violations 0
- retry-none: answered 400/s, reserved 46/s, conflicts 88.5%, retries/request 0.00, p50 60 ms, p99 96 ms, violations 0

The checker found 0 violations in 18/18 runs. Discussion: see the experiments report, E1.
Data: `results.csv`, `../raw/e1/`.
