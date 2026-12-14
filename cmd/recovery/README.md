# recovery

Resolves stale `skygrid:*` prepared transactions (docs/design.md section 4).

```bash
go run ./cmd/recovery                 # loop every recovery.scan_interval_ms
go run ./cmd/recovery -once -min-age 0s   # resolve everything now and exit
```

For each prepared transaction older than `recovery.prepared_age_threshold_ms`
it inserts `ABORT` into `decision_log` (`ON CONFLICT DO NOTHING`), re-reads the
stored decision and runs `COMMIT PREPARED` or `ROLLBACK PREPARED` on every
shard that holds it. Shards that are down are skipped until the next scan.
