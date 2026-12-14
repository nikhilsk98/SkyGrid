# E5: coordinator failure

**Question.** When a coordinator dies in the middle of 2PC, are in-doubt
transactions resolved, how long do they block cells, and what do clients see?

**Hypothesis.**
- Recovery resolves every prepared transaction once it is older than `prepared_age_threshold_ms` (5 s): rolled back if the coordinator crashed after PREPARE (presumed abort), committed if the decision was already logged.
- The checker stays clean.
- Stopping one of two coordinators on AWS costs only the requests in flight on that task, because the ALB health check removes it.

**Setup.**
- **Local** (`run_local.sh`): `scripts/crash_test.sh` starts a coordinator with `CRASH_AFTER=prepare` or `decision`, offers 50 req/s with 50% cross-shard paths, and the process exits (code 3) on the first cross-shard request it reaches. It records the in-doubt transactions, the time until recovery resolves them, the requests left unanswered, and the checker. 3 runs per crash point.
- **AWS** (`run.sh`): 2 coordinators, 100 users × 2 req/s, 50% cross-shard. One coordinator task is stopped with `aws ecs stop-task` 20 s into the measured window; the run records the time until the ALB again has 2 healthy targets. 3 runs.

**Outcome.** Confirmed.
- Local, crash after PREPARE: recovery rolled back the in-doubt transactions (3, 7, 3 per run) in 7.1, 7.1, 6.7 s.
- Local, crash after the decision: recovery committed them (3, 4, 3) in 6.1, 6.0, 6.0 s.
- Checker clean in 6/6 local runs.
- AWS, one of 2 coordinators stopped with `ecs stop-task` (graceful SIGTERM): 0 client errors and 0 503s across 3 runs. Back to 2 healthy targets after 36, 36, 36 s. No prepared transactions were left for recovery. Checker clean in 3/3.
Data: `results.csv`, `../raw/e5/local-*/run*/result.json`, `../raw/e5/aws-stop-coordinator/`.
