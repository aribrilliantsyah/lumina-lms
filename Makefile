# Postgres runs on the host (no Docker): user postgres, database db_lumina_go.
PGUSER ?= postgres
PGPASSWORD ?= postgres
PGHOST ?= localhost
PGPORT ?= 5432
PGDB ?= db_lumina_go

DEV_DB := postgres://$(PGUSER):$(PGPASSWORD)@$(PGHOST):$(PGPORT)/$(PGDB)?sslmode=disable
# Tests create and drop throwaway databases through this admin connection.
TEST_DB := postgres://$(PGUSER):$(PGPASSWORD)@$(PGHOST):$(PGPORT)/postgres?sslmode=disable

export PGPASSWORD

.PHONY: db redis test lint frontend build run migrate

db:
	psql -h $(PGHOST) -p $(PGPORT) -U $(PGUSER) -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$(PGDB)'" | grep -q 1 \
	  || psql -h $(PGHOST) -p $(PGPORT) -U $(PGUSER) -d postgres -c "CREATE DATABASE $(PGDB)"

redis:
	cd deploy/redis && docker compose up -d

test:
	LMS_TEST_DATABASE_URL='$(TEST_DB)' go test ./...

lint:
	golangci-lint run

frontend:
	cd frontend && pnpm install && pnpm build

build: frontend
	go build -o bin/lms ./cmd/lms

migrate: db
	LMS_DATABASE_URL='$(DEV_DB)' LMS_ADMIN_PASSWORD=$${LMS_ADMIN_PASSWORD:-admin} go run ./cmd/lms migrate

run: build db
	LMS_DATABASE_URL='$(DEV_DB)' LMS_ADMIN_PASSWORD=$${LMS_ADMIN_PASSWORD:-admin} ./bin/lms serve
