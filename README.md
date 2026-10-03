# lumina-go

LMS backend in Go (Echo + PostgreSQL) serving the Frappe LMS Vue frontend unchanged. One binary, one database.

## Requirements
- Go 1.27, Node 24 + pnpm
- PostgreSQL on the host (default: `postgres:postgres@localhost:5432`, database `db_lumina_go`)
- Optional: Redis via `deploy/redis` (not used by the backend yet)
- Optional: Chrome/Chromium or wkhtmltopdf on PATH for certificate PDFs

## Run locally
```bash
cp .env.example .env   # edit port, database, admin password, SMTP
make run               # build frontend + binary, create DB if missing, serve
make redis             # optional, Redis on REDIS_PORT
```
Open http://localhost:8000/login (or your `LMS_PORT`). Log in as `Administrator` with `LMS_ADMIN_PASSWORD`.

Add users:
```bash
LMS_PASSWORD=secret ./bin/lms user add teacher@example.com Teacher "Course Creator"
```

For frontend dev with hot reload, run the server, then `cd frontend && pnpm dev` (port 8080, proxies `/api`, `/socket.io` and files).

## Configuration
Everything is set in `.env`. The binary reads `./.env` on start, or the file named in `LMS_ENV_FILE`. Exported shell variables override the file. `.env.example` documents every key:

| Var | Default | |
|---|---|---|
| `LMS_PORT` | `8000` | listen port |
| `LMS_ADDR` | `:$LMS_PORT` | full listen address, overrides the port |
| `LMS_DATABASE_URL` | (required) | Postgres DSN |
| `LMS_TEST_DATABASE_URL` | | admin DSN used by Go tests |
| `LMS_PATH` | `lms` | SPA URL prefix |
| `LMS_SITE_NAME` | `lms.localhost` | boot site name and Socket.IO namespace |
| `LMS_FILES_DIR` | `./data/files` | uploads |
| `LMS_ADMIN_PASSWORD` | | applied to Administrator on start |
| `LMS_DEV` | | `1` turns on debug logs and logs every failing API call |
| `LMS_COOKIE_SECURE` | | `1` behind HTTPS |
| `LMS_SMTP_HOST/PORT/USER/PASSWORD/FROM` | | outgoing mail. An Email Account in Settings works as well |
| `REDIS_PORT` | `6379` | `make redis` host port |

## Tests
```bash
make test                                    # Go unit + HTTP tests (creates throwaway DBs)
make test-frontend                           # vitest
PLAYWRIGHT_BASE_URL=http://localhost:8000 npx playwright test   # e2e against a running server
```

Docs: `docs/superpowers/specs` (design), `docs/superpowers/plans` (roadmap, inventory).
