# Coordinator API (v1)

All bodies are JSON, and every response has `Content-Type: application/json`.
Coordinates are 0-based: `0 <= x < grid.width`, `0 <= y < grid.height`.

General rules:
- Unknown JSON fields in a request body are rejected with `400 INVALID`.
- Request bodies are limited to 1 MB.
- A wrong HTTP method on a known path returns `405 Method Not Allowed` with an
  `Allow` header listing the accepted method.

## POST /reserve

Reserve the full flight path for a drone. All-or-nothing: either every
(cell, slot) on the path is reserved, or none are.

### Request
```json
{
  "drone_id": 57,
  "from": { "x": 3,  "y": 10 },
  "to":   { "x": 80, "y": 62 },
  "start_slot": 1795000100
}
```
`start_slot` uses the slot clock from `design.md` section 2:
`slot = unix_ms / slot_duration_ms`. It must lie inside the window
`current_slot - clock_skew_tolerance_slots <= start_slot <= current_slot + max_future_slots`
(defaults 2 and 3600), measured on the coordinator's clock, or the request is
rejected with 400. `drone_id` must be a non-negative 32-bit integer.

### 200 OK: reserved
```json
{
  "status": "RESERVED",
  "txn_id": "coord-1-1795000000000-000123",
  "start_slot": 1795000102,
  "end_slot": 1795000231,
  "path_length": 130,
  "shards": [0, 1, 2, 3],
  "cross_shard": true,
  "attempts": 3
}
```
`start_slot` may be later than requested if the drone had to delay departure
(see retry policy in `design.md`). Here two `unique_violation` retries pushed
departure from slot `1795000100` to `1795000102`, so `attempts` is 3.
`path_length = |80-3| + |62-10| + 1 = 130` and
`end_slot = start_slot + path_length - 1`. The path crosses regions
0, 1, 2, 3, 4 (along `y = 10`) and 9, 14 (along `x = 80`), which the seeded
`region_id % 4` placement maps to shards 0, 1, 2, 3.

### 409 Conflict: could not reserve within `max_attempts`
```json
{
  "status": "CONFLICT",
  "txn_id": "coord-1-1795000000000-000124",
  "attempts": 5,
  "reason": "cell 4580 slot 1795000216 already reserved"
}
```
`attempts` counts every try including the first, so on a 409 it equals
`coordinator.max_attempts` (default 5). Lock timeouts and `start_slot + 1`
delays share that one budget (see retry policy in `design.md`).

Possible `reason` values:
- `cell <C> slot <S> already reserved`: the last attempt hit `unique_violation`.
- `lock timeout on shard <N>`: the last attempt hit `lock_not_available`.
- `start_slot window exhausted`: `start_slot + 1` retries pushed departure
  past `current_slot + max_future_slots`.
- `transaction aborted (decision log)`: the last attempt was a cross-shard
  transaction whose commit decision lost to the recovery service's ABORT
  (or could not be logged, so it was presumed aborted).

In this example a request identical to the one above hit `unique_violation` on every
attempt, so the fifth attempt started at slot `1795000104` and failed at cell
4580 = (80, 45), which is step 112 of the path: `1795000104 + 112 = 1795000216`.

### 503 Service Unavailable
```json
{ "status": "UNAVAILABLE", "reason": "shard 0 unreachable" }
```
Returned when the final attempt failed with a shard error (unreachable shard
or connection error), or when the request ran past
`coordinator.request_timeout_ms` (`"reason": "request timed out"`), or when
the 2PC decision could not be written or read
(`"reason": "decision log unavailable"`; the outcome is then decided by the
recovery service). From
Phase 2 it is also returned while a region is migrating:
```json
{ "status": "UNAVAILABLE", "reason": "region 7 is migrating" }
```

### 400 Bad Request
```json
{ "status": "INVALID", "reason": "to.x out of range" }
```
Also returned when `start_slot` is before the window (more than
`clock_skew_tolerance_slots` behind the current slot):
```json
{ "status": "INVALID", "reason": "start_slot 1794999990 is in the past (current slot 1795000000)" }
```
or after it (more than `max_future_slots` ahead):
```json
{ "status": "INVALID", "reason": "start_slot 1795003601 is more than 3600 slots ahead (current slot 1795000000)" }
```
and for malformed JSON or unknown fields:
```json
{ "status": "INVALID", "reason": "json: unknown field \"priority\"" }
```

## GET /health
`200 {"status":"ok"}` when the metadata DB answers a ping within 1 s, otherwise
`503 {"status":"unavailable","reason":"metadata db unreachable"}`.

## GET /metrics
Prometheus format (added in Phase 4). Metric names are fixed in `design.md`.
