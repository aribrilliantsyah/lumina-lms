DEV_DB := postgres://lms:lms@localhost:5433/lms?sslmode=disable
TEST_DB := postgres://lms:lms@localhost:5433/postgres?sslmode=disable

.PHONY: db test lint frontend build run migrate

db:
	docker compose up -d postgres

test:
	LMS_TEST_DATABASE_URL=$(TEST_DB) go test ./...

lint:
	golangci-lint run

frontend:
	cd frontend && pnpm install && pnpm build

build: frontend
	go build -o bin/lms ./cmd/lms

migrate:
	LMS_DATABASE_URL=$(DEV_DB) LMS_ADMIN_PASSWORD=$${LMS_ADMIN_PASSWORD:-admin} go run ./cmd/lms migrate

run: build
	LMS_DATABASE_URL=$(DEV_DB) LMS_ADMIN_PASSWORD=$${LMS_ADMIN_PASSWORD:-admin} ./bin/lms migrate
	LMS_DATABASE_URL=$(DEV_DB) ./bin/lms serve
