# simulator
Open-loop load generator: sends `POST /reserve` requests at a fixed rate and
writes per-request results. Phase 1 (basic), extended in Phases 4-5.

```bash
make run-simulator ARGS="-duration 30s -rate 200 -drones 1000 -seed 1"
make run-simulator ARGS="-hot-spot -duration 30s"
```

Defaults come from the `simulator` section of `config/skygrid.yaml`; flags override them.

| flag | default | meaning |
|---|---|---|
| `-url` | `simulator.coordinator_url` | coordinator base URL |
| `-drones` | `simulator.drones` | `drone_id` is uniform in `[1, drones]` |
| `-rate` | `simulator.request_rate_per_sec` | offered requests per second |
| `-duration` | `simulator.duration_sec` | how long to offer load (Go duration, e.g. `30s`) |
| `-cross-region-ratio` | `simulator.cross_region_ratio` | probability that `to` is in a different region than `from` |
| `-hot-spot` | `simulator.hot_spot` | 80% of destinations are drawn from region 12 |
| `-seed` | `1` | same seed, same request sequence |
| `-lead-slots` | `5` | `start_slot = current slot + lead-slots` |
| `-workers` | `256` | maximum requests in flight |
| `-out` | `results/YYYYMMDD-HHMMSS-<uniform\|hotspot>` | output directory |

**Open loop.** A ticker fires `rate` times per second. If all workers are busy
when it fires, that request is recorded as `DROPPED` and never sent, so a slow
coordinator cannot slow down the offered load.

**Output.**
- `requests.csv`: one row per planned request
  (`seq,sent_unix_ms,drone_id,from_x,from_y,to_x,to_y,hot,requested_slot,http_code,status,start_slot,delay_slots,attempts,cross_shard,latency_ms,txn_id,error`).
- `summary.json`: the options used, offered vs achieved req/s, counts per
  status (plus `DROPPED` and `TRANSPORT_ERROR`), latency percentiles overall
  and for reserved requests, attempts, delay slots, and the retry distribution.

409s are normal results; the simulator exits non-zero only on setup errors.
