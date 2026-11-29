# coordinator
Stateless HTTP service. Computes paths, routes cells to shards via the cached
routing table, and runs single-shard transactions or 2PC.
Phase 1: single shard. Phase 2: sharding + 2PC. Spec: `docs/design.md` sections 2-5.
