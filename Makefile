.PHONY: up down reset verify logs psql-meta psql-shard lint fmt build test docker-build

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

SERVICES := coordinator recovery simulator checker

# Build every binary into bin/.
build:
	@mkdir -p bin
	@for s in $(SERVICES); do \
		echo "go build -o bin/$$s ./cmd/$$s"; \
		go build -o bin/$$s ./cmd/$$s || exit 1; \
	done

test:
	go test -race ./...

# One image per binary, tagged skygrid-<service>:dev (native architecture).
docker-build:
	@for s in $(SERVICES); do \
		echo "docker build skygrid-$$s:dev"; \
		docker build -f deploy/Dockerfile --build-arg SERVICE=$$s -t skygrid-$$s:dev . || exit 1; \
	done
