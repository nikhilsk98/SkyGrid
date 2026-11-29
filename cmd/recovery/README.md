# recovery
Periodically scans each shard's `pg_prepared_xacts` for stale `skygrid:*`
transactions and resolves them using the decision log (presumed abort).
Phase 3. Spec: `docs/design.md` section 4.
