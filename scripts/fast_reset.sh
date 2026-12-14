#!/usr/bin/env bash
# Fast reset of the local databases between experiment runs: roll back any
# leftover SkyGrid prepared transactions, empty reservations, flights and the
# decision log. Much faster than `make reset` (no container restart).
# The routing table is left alone; run cmd/seed afterwards.
set -euo pipefail
cd "$(dirname "$0")/.."
SHARDS="${SHARDS:-0 1 2 3}"
for s in $SHARDS; do
  for gid in $(docker compose exec -T "shard-$s" psql -U skygrid -d skygrid -tAc \
      "SELECT gid FROM pg_prepared_xacts WHERE gid LIKE 'skygrid:%' AND database = current_database()"); do
    docker compose exec -T "shard-$s" psql -U skygrid -d skygrid -qc "ROLLBACK PREPARED '$gid'" >/dev/null
  done
  docker compose exec -T "shard-$s" psql -U skygrid -d skygrid -qc "TRUNCATE reservations" >/dev/null
done
docker compose exec -T metadata psql -U skygrid -d skygrid -qc "TRUNCATE flights, decision_log" >/dev/null
echo "databases emptied (shards: $SHARDS)"
