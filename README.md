# lumina-go

An LMS (Frappe Learning's Vue frontend) running on a Go backend. There is no Python, no Frappe/bench, no Redis and no Node at runtime. It ships as **one binary plus one PostgreSQL database**.

## Tech stack

| Layer | Technology |
|---|---|
| Language / runtime | Go 1.27, a single static binary (`bin/lms`) |
| HTTP server | [Echo v5](https://github.com/labstack/echo) that speaks Frappe's wire protocol (`/api/method/*`, `/api/resource/*`) unchanged for the frontend |
| Database | PostgreSQL (host install), driver [pgx v5](https://github.com/jackc/pgx), SQL builder [squirrel](https://github.com/Masterminds/squirrel) |
| Schema / migrations | DocType JSON is embedded and synced to tables on start. System tables use [goose](https://github.com/pressly/goose) (`migrations/`) |
| Realtime (WebSocket) | Socket.IO server in Go ([zishang520/socket.io](https://github.com/zishang520/socket.io)), namespace `/<site>`, same process and port as HTTP |
| Background jobs | In-process scheduler (`internal/jobs`: hourly/daily jobs that replace the Frappe scheduler) plus goroutine enqueue for one-off work |
| Email | Postgres outbox (`mail_outbox`), sent every 30 s over SMTP with [go-mail](https://github.com/wneessen/go-mail) |
| Auth | Session cookie and CSRF token stored in Postgres (`sessions`), passwords hashed with argon2id |
| Templates | `html/template` for server pages, [pongo2](https://github.com/flosch/pongo2) for Jinja-style email/certificate templates, [bluemonday](https://github.com/microcosm-cc/bluemonday) for HTML sanitising |
| Files | Local disk (`LMS_FILES_DIR`), served at `/files` and `/private/files` with permission checks |
| Certificate PDF | Headless Chrome/Chromium or wkhtmltopdf, whichever is on `PATH` |
| Frontend | Vue 3, vue-router, Pinia, frappe-ui, `@framework/ui` (vendored), Tailwind CSS 3, `@lucide/vue` icons, socket.io-client |
| Frontend build | Vite 7 + PWA plugin, pnpm. The output (`web/dist`) is embedded into the binary with `go:embed` |
| Tests | Go `testing` + testify (each test gets a throwaway Postgres DB cloned from a template), Vitest, Playwright |

### What replaced what

| Frappe LMS (Python) | lumina-go |
|---|---|
| Frappe framework + bench | `cmd/lms` (one binary) |
| MariaDB | PostgreSQL |
| Python whitelisted methods (`lms.lms.api.*`, `frappe.client.*`) | Go handlers under the same names. All 175 methods the frontend calls are implemented |
| Redis cache / queue + RQ workers | Not needed: sessions and mail outbox live in Postgres, jobs run inside the process |
| Frappe scheduler | `internal/jobs` |
| Node socket.io server (`realtime/`) | Socket.IO inside the Go binary |
| Jinja (www/, emails) | `html/template` / pongo2 |
| Desk UI (`/app`) | Not shipped. Every setting the LMS needs lives in the LMS Settings dialog |

## Requirements

- Go 1.27, Node 24 + pnpm (needed to build the frontend only)
- PostgreSQL on the host. Default `postgres:postgres@localhost:5432`, database `db_lumina_go` (created automatically)
- Optional: Chrome/Chromium or wkhtmltopdf on `PATH` for certificate PDFs

## Run locally

```bash
cp .env.example .env   # port, database, admin password
make run               # build frontend + binary, create DB if missing, migrate, serve
```

Open http://localhost:8000 (or your `LMS_PORT`). Log in as `Administrator` with the password from `LMS_ADMIN_PASSWORD`.

Add users from the CLI (or sign up at `/signup`, or use Settings → Members):

```bash
LMS_PASSWORD=secret ./bin/lms user add teacher@example.com Teacher "Course Creator"
LMS_PASSWORD=secret ./bin/lms user passwd teacher@example.com
```

Roles: `LMS Student` (default), `Course Creator`, `Moderator`, `Batch Evaluator`, `System Manager`.

Frontend dev with hot reload: keep the server running, then run `cd frontend && pnpm dev` (port 8080, which proxies `/api`, `/socket.io` and files to the server).

### Email

Signup, forgot-password, enrolment and certificate mails are queued in Postgres and go out once a mail server is configured:

1. **In the app** (preferred): Settings → Email Accounts → add an account with *Enable Outgoing* and *Default Outgoing* checked.
2. **Or in `.env`**: `LMS_SMTP_HOST`, `LMS_SMTP_PORT`, `LMS_SMTP_USER`, `LMS_SMTP_PASSWORD`, `LMS_SMTP_FROM`. These are used only when no default outgoing account exists.

Mail queued before a server was configured is sent once one is set. Failed sends are retried up to 5 times.

## Configuration

Everything is set in `.env`. The binary reads `./.env` on start, or the file named in `LMS_ENV_FILE`. Shell-exported variables override the file.

| Var | Default | |
|---|---|---|
| `LMS_PORT` | `8000` | listen port |
| `LMS_ADDR` | `:$LMS_PORT` | full listen address, overrides the port |
| `LMS_DATABASE_URL` | (required) | Postgres DSN |
| `LMS_TEST_DATABASE_URL` | | admin DSN used by Go tests to create throwaway DBs |
| `LMS_PATH` | `lms` | SPA URL prefix |
| `LMS_SITE_NAME` | `lms.localhost` | boot site name and Socket.IO namespace |
| `LMS_FILES_DIR` | `./data/files` | uploads |
| `LMS_ADMIN_PASSWORD` | | applied to Administrator on every start |
| `LMS_DEV` | | `1` = debug logs, log every failing API call |
| `LMS_COOKIE_SECURE` | | `1` behind HTTPS |
| `LMS_SMTP_HOST/PORT/USER/PASSWORD/FROM` | | mail fallback (see Email) |

## Project layout

```
cmd/lms/              entry point: serve | migrate | user add | user passwd
internal/
  app/                wiring: Echo, middleware, areas, scheduler
  compat/             Frappe wire protocol, errors, method registry, inventory.tsv
  schema/             embedded DocType JSON (72 LMS + 33 core) → Postgres tables
  store/ model/       SQL access, document lifecycle (validate, hooks, naming, permissions)
  perm/               role permissions (same matrix as Frappe docperms)
  auth/ realtime/     sessions/CSRF/login, Socket.IO
  files/ mail/ jobs/  uploads, mail outbox, scheduler
  web/                login page, SPA shell + boot data, embedded assets
  domain/<area>/      business logic per area: course, lesson, assessment, batch,
                      evaluation, community, admin, payment, job, shell
migrations/           system tables (sessions, passwords, mail outbox)
frontend/             Vue app (pnpm), builds into web/dist
e2e/                  Playwright specs
```

## Make targets

| | |
|---|---|
| `make run` | build everything and serve |
| `make build` | `pnpm install && pnpm build`, then `go build -o bin/lms` |
| `make migrate` | create DB if missing, migrate, sync schema, seed |
| `make db` | create the database if missing |
| `make test` | Go tests |
| `make test-frontend` | Vitest |

E2E against a running server: `PLAYWRIGHT_BASE_URL=http://localhost:8000 npx playwright test`.

## Docs

- `docs/superpowers/specs/2026-10-02-go-backend-design.md`: architecture and decisions
- `docs/superpowers/plans/`: roadmap and method inventory
- `docs/superpowers/AGENT_BRIEF.md`: conventions for working on an area
