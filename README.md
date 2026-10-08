<p align="center"><img src="branding/lumina-lockup.svg" alt="Lumina" height="72" /></p>

# Lumina

Lumina is a self-hosted learning management system. Use it to run courses, batches, live classes, quizzes, assignments, programming exercises and certificates, all from one Go binary and one PostgreSQL database. Python, Redis and a separate Node service are not needed at runtime.

> **A fork of Frappe Learning, rewritten in Go.** Lumina started from [Frappe Learning](https://github.com/frappe/lms) (Frappe LMS), whose backend runs on the Python [Frappe Framework](https://github.com/frappe/frappe) with MariaDB and Redis. In Lumina that backend has been rewritten from scratch in Go on PostgreSQL. The Vue frontend and its UI library [`frappe-ui`](https://github.com/frappe/frappe-ui) are kept from upstream, and the Go server speaks the same API (`/api/method/*`, `/api/resource/*`), so the frontend runs with few changes. Lumina is not affiliated with or endorsed by Frappe Technologies.

| | Frappe Learning (upstream) | Lumina (this fork) |
|---|---|---|
| Backend | Python, Frappe Framework | Go, Echo |
| Database | MariaDB | PostgreSQL |
| Background jobs / cache | Redis + RQ workers | in-process scheduler, Postgres outbox |
| Realtime | Node.js Socket.IO service | Socket.IO inside the Go binary |
| Deploy | bench, several processes | one binary + PostgreSQL |
| Frontend | Vue 3 + frappe-ui | same, rebranded and extended |

The product is white-label: you set the name, logo and help links in the app. Lumina is the course app only; a marketing or landing site lives separately and can show the catalogue through the API.

## Features

| Area | What you get |
|---|---|
| Courses | Chapters, lessons (rich text, video, embeds, SCORM), progress tracking, reviews, paid courses |
| Batches & programs | Cohorts with schedules, seats, live classes (Zoom / Google Meet), announcements, learning paths |
| Assessments | Quizzes, assignments, programming exercises with a self-hosted code runner |
| Certificates | Automatic on completion, after an evaluation, in bulk for a batch, or issued by hand (generated from a template **or** an uploaded PDF) with a unique certificate number and a public **/verify** page |
| Course access | `/` opens the course list. With guest access on, visitors browse courses in the normal app layout before signing in. Courses without an image get a flat cover (icon and half-circles in the course colour). Built-in Help Center at `/docs` |
| Getting started | First-run setup wizard (`/setup`) and a quick-start checklist for admins that ticks itself as courses, chapters, lessons, quizzes, students and batches are added |
| Lumina API | REST API at `/api/v1` for other platforms: published courses for another website, and participant accounts and enrollments. Hashed, scoped, IP- or website-restricted, rate-limited keys; a log of every call with leak alerts (Settings → API). Guide at `/docs/lumina-api`, spec at `/api/v1/openapi.json` |
| People | Sign up, forgot password, roles (student, instructor, moderator, evaluator), profiles, jobs board |
| Payments | Razorpay and Stripe, coupons, transactions |
| Admin | Branding, sidebar, email accounts and templates, data import, statistics, API keys and API logs |
| Operations | JSON log files with request ids, daily rotation and monthly archive (see Logs) |
| Realtime | In-app notifications and live updates over Socket.IO |

## Quick start

Requirements: Go 1.27, Node 24+ with pnpm (only to build the frontend), and PostgreSQL running on the host.

```bash
cp .env.example .env     # set the port and database URL
make run                 # builds frontend + binary, creates the DB if missing, migrates, serves
```

Open `http://localhost:8000` (or whatever `LMS_PORT` is set to). A new database sends every page to the **setup wizard** (`/setup`):

1. **Administrator account**: full name, username, email and password. This account gets every role (System Manager, Moderator, Course Creator, Evaluator).
2. **Organisation**: company or institution name, an optional logo (PNG, JPG, WebP or SVG; a square logo also becomes the favicon), time zone and contact email.
3. **Review** the details and finish. You are signed in and land in the app at `/lms`.

The wizard runs only once; after that `/setup` redirects to the login page. The site root `/` opens the course list (`/lms/courses`). To start over from an empty database, run `make reset-db`, which writes a `pg_dump` backup to `data/backups/` first.

To add users from the CLI (you can also sign up at `/signup` or use Settings → Members):

```bash
LMS_PASSWORD=secret ./bin/lms user add teacher@example.com Teacher "Course Creator"
LMS_PASSWORD=secret ./bin/lms user passwd teacher@example.com
```

Roles: `LMS Student` (default), `Course Creator`, `Moderator`, `Batch Evaluator`, `System Manager`.

## Certificates

Lumina can issue a certificate in four ways:

1. **On completion.** Turn on *Completion certificate* in a course's settings. Learners get the certificate when they reach 100%.
2. **After an evaluation.** For paid or batch certificates, an evaluator records a pass and issues the certificate.
3. **In bulk.** Batch → *Generate Certificates* issues one certificate per student.
4. **By hand.** Sidebar → **Certificates** → *Issue Certificate*:
   - *Generate*: the PDF is rendered from a certificate template whenever it is downloaded.
   - *Upload PDF*: store a finished PDF, for example a signed certificate or one from offline training.
   - Fill in the member, a course, batch or free title, the issue and expiry dates, evaluator, grade and remarks.
   - Leave **Certificate number** empty to get `CERT-<year>-00001` (counted per year), or type your own. Numbers are unique regardless of case.

Every published certificate can be checked at `/verify?number=<number>`. The check works without logging in and shows the holder, the course, the dates and whether the certificate has expired.

Generated PDFs need Chrome/Chromium or wkhtmltopdf on the server's `PATH`. Uploaded PDFs do not.

## Email

Signup, password reset, enrolment and certificate emails are queued in Postgres and sent once a mail server is configured. There are two ways to configure one:

1. **In the app** (preferred): Settings → Email Accounts, then add an account with *Enable Outgoing* and *Default Outgoing* checked.
2. **In `.env`**: set `LMS_SMTP_HOST`, `LMS_SMTP_PORT`, `LMS_SMTP_USER`, `LMS_SMTP_PASSWORD` and `LMS_SMTP_FROM`. These are used only when no default outgoing account exists.

Mail queued before a server was configured goes out once one is set. A failed send is retried up to 5 times.

## Configuration

All settings live in `.env`. On start the binary reads `./.env`, or the file named in `LMS_ENV_FILE`. Variables exported in the shell take precedence over the file.

| Variable | Default | |
|---|---|---|
| `LMS_PORT` | `8000` | listen port |
| `LMS_ADDR` | `:$LMS_PORT` | full listen address; overrides the port |
| `LMS_DATABASE_URL` | (required) | Postgres DSN |
| `LMS_TEST_DATABASE_URL` | | admin DSN the Go tests use to create throwaway databases |
| `LMS_PATH` | `lms` | URL prefix of the app |
| `LMS_SITE_NAME` | `lms.localhost` | site name and Socket.IO namespace |
| `LMS_FILES_DIR` | `./data/files` | where uploads are stored |
| `LMS_DEV` | | `1` turns on debug-level logs |
| `LMS_COOKIE_SECURE` | | set to `1` when running behind HTTPS |
| `LMS_LOG_DIR` | `./logs` | log files; `-` turns file logging off |
| `LMS_LOG_ARCHIVE_DAYS` | `30` | daily log files older than this are gzipped into `logs/archive/YYYY-MM/` |
| `LMS_LOG_KEEP_DAYS` | `365` | archives older than this are deleted; `0` keeps them |
| `LMS_SMTP_HOST/PORT/USER/PASSWORD/FROM` | | mail fallback (see Email) |
| `LMS_SIGNUP_DISABLED` | `0` | `1` forces self sign-up off, whatever **Disable Signup** says in the settings |
| `LMS_DAK_SSO_URL` | | dak.co.id SSO issuer, e.g. `https://dak.co.id/sso/lms` (see Integrasi dak.co.id) |
| `LMS_DAK_SSO_SECRET` | | shared secret for DAK SSO tokens (= `SSO_LMS_SECRET` on dak.co.id) |
| `LMS_DAK_CHECKOUT_URL` | | e.g. `https://dak.co.id/kursus`; paid courses are bought there |

Branding (name, logo, favicon), guest access, the sidebar and integrations are configured in the app under **Settings**.

## Integrasi dak.co.id

Lumina dapat dipasang sebagai LMS ekosistem DAK (dak.co.id · daksara.com). Spesifikasi lengkap: `docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`. Semua env opsional; bila kosong fiturnya mati dan Lumina berjalan seperti biasa.

```
LMS_SIGNUP_DISABLED=1
LMS_DAK_SSO_URL=https://dak.co.id/sso/lms
LMS_DAK_SSO_SECRET=<sama dengan SSO_LMS_SECRET>
LMS_DAK_CHECKOUT_URL=https://dak.co.id/kursus
```

**Login peserta (SSO).** Bila `LMS_DAK_SSO_URL` dan `LMS_DAK_SSO_SECRET` terisi, halaman `/login` menampilkan tombol **Masuk dengan akun DAK** (tanpa keduanya `/sso/dak` dan `/sso/dak/start` 404):

1. `GET /sso/dak/start?redirect-to=<path>` → 302 ke `{LMS_DAK_SSO_URL}?return=<path>`.
2. dak.co.id memastikan member login dan emailnya terverifikasi, lalu 302 ke `https://<lms>/sso/dak?token=<token>&return=<path>`.
3. `GET /sso/dak` memeriksa token (HMAC-SHA256, `aud` = `lms`, TTL 60 detik, nonce sekali pakai di tabel `dak_sso_nonces`). User dicari berdasarkan email; bila belum ada dibuat sebagai `LMS Student` dengan `external_id` = id member DAK. Sesi dibuat dan peserta diarahkan ke `return` (hanya path lokal; selain itu `/lms`).
4. Token rusak, kedaluwarsa atau dipakai ulang → 400 dengan link "Coba lagi". Akun nonaktif, `Administrator`/`Guest`, System User, atau ber-role System Manager/Moderator/Course Creator/Batch Evaluator → 403: SSO tidak pernah membuka sesi staf. Staf tetap masuk dengan password di `/login`.

**Signup.** `LMS_SIGNUP_DISABLED=1` mematikan signup mandiri (`lms.lms.user.sign_up`, halaman `/signup`, link "Sign up") meskipun setting **Disable Signup** di aplikasi bernilai 0. Akun peserta datang dari dak.co.id.

**Kursus berbayar.** Dengan `LMS_DAK_CHECKOUT_URL`, tombol **Buy this course** pada kursus berbayar menuju `{LMS_DAK_CHECKOUT_URL}/{course}/beli`, dan `/billing/course/...` langsung dialihkan ke sana. Setelah pembayaran `paid`, dak.co.id meng-enroll peserta lewat `POST /api/v1/participants/:email/enrollments`. Batch dan sertifikat berbayar tetap memakai alur Billing bawaan.

**API key** (Settings → API):

| Klien | Scope |
|---|---|
| dak.co.id | `courses:read`, `participants:write`, `enrollments:write` |
| daksara.com | `courses:read` |

## Logs

The server writes readable text to the console and one JSON object per line to `logs/lumina.log`:

```
{"time":"2026-10-04T15:04:05.123+07:00","level":"ERROR","msg":"method failed",
 "source":{"function":"lms/internal/compat.(*Registry).Handler.func1","file":"internal/compat/registry.go","line":164},
 "api_method":"lms.api_keys.create","err":"...","request_id":"5f2c9a1e0b7d4c36","user":"ari@lumina.local"}
```

- Every API call gets one line (`request`, `request rejected` for 4xx, `request failed` for 5xx) with method, path, status, `duration_ms`, size and client IP.
- Errors carry the file, line and function that logged them; panics also carry the stack.
- Every request has an id, sent back as the `X-Request-ID` header and, on a 5xx, in the error body. `grep <id> logs/lumina.log` shows everything that request did. An `X-Request-ID` from a reverse proxy is kept.
- Passwords, keys, tokens and cookies are written as `[redacted]`.

Rotation: at the first write of a new day `lumina.log` is renamed to `lumina-YYYY-MM-DD.log`. Daily files older than `LMS_LOG_ARCHIVE_DAYS` (30) are gzipped into `logs/archive/YYYY-MM/`, and archives older than `LMS_LOG_KEEP_DAYS` (365) are deleted. Read an archive with `zcat logs/archive/2026-08/lumina-2026-08-14.log.gz | jq`.

## Tech stack

| Layer | Technology |
|---|---|
| Runtime | Go 1.27, one static binary (`bin/lms`) |
| HTTP | [Echo v5](https://github.com/labstack/echo). Serves the API the frontend expects (`/api/method/*`, `/api/resource/*`) |
| Database | PostgreSQL via [pgx v5](https://github.com/jackc/pgx) and [squirrel](https://github.com/Masterminds/squirrel) |
| Schema | Embedded DocType JSON, synced to tables on start. System tables use [goose](https://github.com/pressly/goose) migrations |
| Realtime | Socket.IO in Go ([zishang520/socket.io](https://github.com/zishang520/socket.io)), on the same port as HTTP |
| Jobs | In-process scheduler (`internal/jobs`) plus goroutines for one-off work. No queue server |
| Email | Postgres outbox, sent over SMTP with [go-mail](https://github.com/wneessen/go-mail) |
| Auth | Session cookie and CSRF token stored in Postgres; argon2id password hashes |
| Templates | `html/template` (public site, Help Center), [pongo2](https://github.com/flosch/pongo2) (emails, certificates), [goldmark](https://github.com/yuin/goldmark) (Help Center Markdown), [bluemonday](https://github.com/microcosm-cc/bluemonday) (sanitising) |
| Files | Local disk, served at `/files` and `/private/files` with permission checks |
| Frontend | Vue 3, vue-router, Pinia, frappe-ui, Tailwind CSS, `@lucide/vue`, socket.io-client |
| Frontend build | Vite 7 + PWA, pnpm. The build output (`web/dist`) is embedded with `go:embed` |
| Tests | Go `testing` + testify (each test gets its own Postgres database), Vitest, Playwright |

## Project layout

```
cmd/lms/              entry point: serve | migrate | user add | user passwd
internal/
  app/                wiring: Echo, middleware (request id, access log), areas, scheduler
  logging/            log setup, rotation and archive
  extapi/             Lumina API /api/v1: keys, courses, participants, request log
  compat/             wire protocol, errors, method registry
  schema/             embedded DocType JSON → Postgres tables
  store/ model/       SQL access, document lifecycle (validate, hooks, naming, permissions)
  perm/               role permissions
  auth/ realtime/     sessions, CSRF, login; Socket.IO
  files/ mail/ jobs/  uploads, mail outbox, scheduler
  helpdocs/           Help Center articles (Markdown, embedded)
  web/                login page, app shell + boot data, embedded assets
  domain/<area>/      business logic: course, lesson, assessment, batch, evaluation
                      (incl. certificates), community, admin, payment, job, shell,
                      site (/docs, /verify)
migrations/           system tables (sessions, passwords, mail outbox, API keys and log)
frontend/             Vue app (pnpm), builds into web/dist
branding/             Lumina logo sources
e2e/                  Playwright specs
```

## Development

| Command | |
|---|---|
| `make run` | build everything and serve |
| `make build` | `pnpm install && pnpm build`, then `go build -o bin/lms` |
| `make migrate` | create the DB if missing, migrate, sync schema, seed |
| `make reset-db` | back up, then drop and recreate the DB and uploads (next start opens `/setup`) |
| `make test` | Go tests |
| `make test-frontend` | Vitest |

For frontend hot reload, keep the server running and run `cd frontend && pnpm dev` (port 8080; it proxies `/api`, `/socket.io` and file requests to the server).

To run E2E tests against a running server: `PLAYWRIGHT_BASE_URL=http://localhost:8000 npx playwright test`.

To edit the Help Center, change the Markdown files in `internal/helpdocs/content/` and rebuild.

## Roadmap

- AI features (course assistant, semantic search with pgvector)
- Hardening: login rate limits, audit log, Dockerfile, CI, backups
- Certificate template editor in the app

## License

AGPL-3.0, the same as upstream Frappe Learning, from which this project is forked. See [LICENSE](LICENSE). "Frappe" is a trademark of Frappe Technologies; it appears here only to name the upstream project and the `frappe-ui` library.
