.PHONY: obs-up obs-down seed-routing up down reset verify logs psql-meta psql-shard lint fmt build test docker-build run-coordinator run-simulator check test-integration checkpoint1

up:
	docker compose up -d --wait

down:
	docker compose down

# Wipes all data and re-runs migrations.
reset:
	docker compose down -v
	docker compose up -d --wait

verify:
	./scripts/verify_setup.sh

logs:
	docker compose logs -f

psql-meta:
	docker compose exec metadata psql -U skygrid -d skygrid

# Usage: make psql-shard N=2
psql-shard:
	docker compose exec shard-$(N) psql -U skygrid -d skygrid

# Go lint (golangci-lint v2, config in .golangci.yml). Same as CI.
lint:
	golangci-lint run ./...

# Apply gofmt + goimports.
fmt:
	golangci-lint fmt ./...

SERVICES := coordinator recovery simulator checker seed ops

# Build every binary into bin/.
build:
	@mkdir -p bin
	@for s in $(SERVICES); do \
		echo "go build -o bin/$$s ./cmd/$$s"; \
		go build -o bin/$$s ./cmd/$$s || exit 1; \
	done

test:
	go test -race ./...

# Unit + integration tests. Needs `make up`; tests use throwaway skygrid_t_* databases.
test-integration:
	SKYGRID_INTEGRATION=1 go test -race -count=1 ./...

# One image per binary, tagged skygrid-<service>:dev (native architecture).
docker-build:
	@for s in $(SERVICES); do \
		echo "docker build skygrid-$$s:dev"; \
		docker build -f deploy/Dockerfile --build-arg SERVICE=$$s -t skygrid-$$s:dev . || exit 1; \
	done

# Serve the coordinator on coordinator.listen_addr (needs `make up`).
run-coordinator:
	go run ./cmd/coordinator

# Generate load against a running coordinator, e.g. make run-simulator ARGS="-hot-spot -duration 30s".
run-simulator:
	go run ./cmd/simulator $(ARGS)

# Verify the safety invariants on every shard (exit 0 clean, 1 violations, 2 error).
check:
	go run ./cmd/checker $(ARGS)

# Prometheus (:9090) and Grafana (:3000, dashboard "SkyGrid") on the laptop.
obs-up:
	docker compose --profile obs up -d prometheus grafana

obs-down:
	docker compose --profile obs stop prometheus grafana
	docker compose --profile obs rm -f prometheus grafana

# Rewrite routing_table, e.g. make seed-routing ARGS="-shards 2 -placement neighbor".
seed-routing:
	go run ./cmd/seed $(ARGS)

# Phase 1 checkpoint: uniform + hot-spot load runs, each followed by the checker.
# SHORT=1 runs a 5 s version (used in CI). Wipes the dev databases.
checkpoint1:
	./scripts/phase1_checkpoint.sh
