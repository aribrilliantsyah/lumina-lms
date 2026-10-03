# Settings come from .env (copy .env.example). The binary reads .env itself;
# make only needs it for psql (db target) and the Redis port.
-include .env
export

LMS_DATABASE_URL ?= postgres://postgres:postgres@localhost:5432/db_lumina_go?sslmode=disable
LMS_TEST_DATABASE_URL ?= postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable
# Database name is the last path segment of LMS_DATABASE_URL.
PGDB := $(lastword $(subst /, ,$(firstword $(subst ?, ,$(LMS_DATABASE_URL)))))
ADMIN_URL := $(subst /$(PGDB)?,/postgres?,$(LMS_DATABASE_URL))

.PHONY: env db redis test test-frontend lint frontend build run migrate

env:
	@test -f .env || (cp .env.example .env && echo "created .env from .env.example")

db: env
	@psql "$(ADMIN_URL)" -tAc "SELECT 1 FROM pg_database WHERE datname='$(PGDB)'" | grep -q 1 \
	  || psql "$(ADMIN_URL)" -c "CREATE DATABASE $(PGDB)"

redis: env
	cd deploy/redis && docker compose --env-file ../../.env up -d

test:
	go test ./...

test-frontend:
	cd frontend && pnpm test

lint:
	golangci-lint run

frontend:
	cd frontend && pnpm install && pnpm build

build: frontend
	go build -o bin/lms ./cmd/lms

migrate: db
	go run ./cmd/lms migrate

run: build db
	./bin/lms serve
