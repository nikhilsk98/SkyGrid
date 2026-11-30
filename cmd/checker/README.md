# checker
Verifies the safety invariants in `docs/design.md` section 6 against the
metadata DB and **every** shard in the config:

1. no `(cell_id, time_slot)` on more than one shard (`double_booking`);
2. every row's `region_id == RegionOfCell(cell_id)` (`wrong_region`);
3. atomicity: for every `flights` row, the union of its `txn_id`'s rows across
   all shards equals exactly `Path(from, to, start_slot)` with matching
   `end_slot` and `drone_id` (`flight_path_mismatch`); a flight with no rows
   (`flight_without_rows`); an `ABORT`ed txn with rows (`aborted_txn_has_rows`);
4. no `skygrid:*` prepared transactions left on any shard (`leftover_prepared_txn`).

Reservations with no `flights` row are a **warning** (`reservations_without_flight`),
because flights are written best-effort.

```bash
make check                      # = go run ./cmd/checker
go run ./cmd/checker -json      # machine-readable report
go run ./cmd/checker -max-examples 5
```

Exit codes: `0` no violations, `1` violations found, `2` the check could not
run (for example a shard is unreachable). Counts are always complete;
`-max-examples` (default 20) only limits the examples printed per type.

Phase 1 keeps one small map entry per reservation in memory, which is fine for
a few million rows.
