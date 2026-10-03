# lumina-go

LMS backend in Go (Echo + PostgreSQL) serving the Frappe LMS Vue frontend unchanged. One binary, one database.

## Requirements
- Go 1.27, Node 24 + pnpm
- PostgreSQL on the host (default: `postgres:postgres@localhost:5432`, database `db_lumina_go`)
- Optional: Redis via `deploy/redis` (not used by the backend yet)
- Optional: Chrome/Chromium or wkhtmltopdf on PATH for certificate PDFs

## Run locally
```bash
make db            # create db_lumina_go if missing
make run           # build frontend + binary, migrate, serve on :8000
```
Open http://localhost:8000/login — `Administrator` / `admin` (set `LMS_ADMIN_PASSWORD` to change).

Add users:
```bash
LMS_DATABASE_URL='postgres://postgres:postgres@localhost:5432/db_lumina_go?sslmode=disable' \
LMS_PASSWORD=secret go run ./cmd/lms user add teacher@example.com Teacher "Course Creator"
```

Frontend dev with hot reload: run the server on :8000, then `cd frontend && pnpm dev` (port 8080, proxies `/api`, `/socket.io`, files).

## Environment
| Var | Default | |
|---|---|---|
| `LMS_DATABASE_URL` | — (required) | Postgres DSN |
| `LMS_ADDR` | `:8000` | listen address |
| `LMS_FILES_DIR` | `./data/files` | uploads |
| `LMS_ADMIN_PASSWORD` | — | sets Administrator password on start |
| `LMS_DEV` | — | `1` = debug logs, log every failing API call |
| `LMS_SMTP_HOST/PORT/USER/PASSWORD/FROM` | — | outgoing mail (or configure an Email Account in Settings) |

## Tests
```bash
make test                                    # Go unit + HTTP tests (creates throwaway DBs)
PLAYWRIGHT_BASE_URL=http://localhost:8000 npx playwright test   # e2e against a running server
```

Docs: `docs/superpowers/specs` (design), `docs/superpowers/plans` (roadmap, inventory).
