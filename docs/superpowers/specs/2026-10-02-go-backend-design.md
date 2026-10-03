# Go Backend Replacement — Design

| | |
|---|---|
| Status | Draft — awaiting review |
| Date | 2026-10-02 |
| Replaces | Frappe Framework (Python) backend of this repo |
| Keeps | `frontend/` (Vue 3 + frappe-ui SPA), behaviour of every LMS feature |
| Decided with user | Go + Echo, PostgreSQL, UI unchanged, no Frappe dependency, greenfield (no production data to migrate) |

## 1. Goal

Run the existing LMS frontend, unchanged in look and behaviour, on a new Go backend backed by PostgreSQL. Ship it as **one Go binary + one PostgreSQL**, with no Python, Frappe, Redis, Node socket server, or MariaDB.

**Success criteria**
1. Every Playwright e2e spec in `e2e/` passes against the Go backend.
2. Every protection covered by the 48 files in `lms/tests/security/` is ported as a Go test, and every one passes.
3. Frontend Vitest suite (`frontend/src/tests`) still passes.
4. `frontend/src` diff limited to the files listed in §6.
5. `go build` produces a single binary that serves API, SPA, assets, websocket, background jobs, and scheduler.

## 2. Non-Goals

- Frappe Desk (`/app`, `/desk`). Those routes redirect to `/lms`. Desk-only features (Print Format editor, Web Page editor) are dropped; see §9.
- Raven chat integration (a Frappe app). `get_raven_setup` reports "not installed".
- Frappe Cloud telemetry/billing hooks.
- Migrating data from an existing Frappe site (greenfield).
- Multi-tenant "sites". One binary serves one site; `site_name` is a config value.

## 3. Architecture

```
Browser (unchanged SPA)
  │  HTTP: /api/method/*, /login, /lms/*, /assets/*, /files/*, /private/files/*
  │  WS:   /socket.io/  (namespace /<site_name>)
  ▼
lms (single Go binary)
  ├─ server      Echo v5: routing, middleware (session, CSRF, recover, logging)
  ├─ compat      Frappe wire protocol: method registry, {"message":…} envelope, exc_type errors
  ├─ schema      DocType registry loaded from DocType JSON + DDL sync to Postgres
  ├─ store       Generic document store: get/list/count/insert/update/delete, child tables, naming
  ├─ perm        Role docperms from JSON, if_owner, permlevel, per-doctype has_permission/query hooks
  ├─ hooks       Doc lifecycle events (validate, before_insert, on_update, on_trash…) per doctype
  ├─ auth        Users, argon2id passwords, sessions (Postgres), login/logout, cookies
  ├─ realtime    Socket.IO server (in-process), publish to user / room / all
  ├─ jobs        in-process periodic scheduler + goroutine enqueuer (mail durable in mail_outbox)
  ├─ web         SPA host (pongo2-rendered index.html with boot data), login page, static assets
  ├─ i18n        .po translations
  └─ domain/*    Hand-written LMS logic, one package per area (course, quiz, batch, …)
        │
        ▼
PostgreSQL 17 (+ pgvector later for AI)
```

### 3.1 Metadata-driven core
The frontend calls generic Frappe CRUD methods about 115 times (`frappe.client.insert/get_list/get_value/set_value/get_count/delete/get`) against about 50 doctypes, with arbitrary `fields` and `filters`. A hand-written endpoint per table cannot satisfy that. So the core reproduces Frappe's metadata model:

- **DocType JSON is the schema source.** The 72 `lms/**/doctype/*/*.json` files are copied verbatim into `internal/schema/doctypes/lms/`. Core doctypes the LMS depends on (User, Has Role, Role, File, Notification Log, Discussion Topic, Discussion Reply, Website Settings, System Settings, Email Template, Address, Currency, Web Page, Comment) are authored in the same JSON format under `internal/schema/doctypes/core/`, with only the fields the LMS reads or writes.
- **DDL sync** (like `bench migrate`): create missing tables and columns; never drop.
- **Generic store + permission engine** serve `frappe.client.*`.
- **Domain logic** (controllers, the 141 whitelisted methods) is hand-written Go in `internal/domain/<area>`. It registers lifecycle hooks and methods with the core.

### 3.2 Storage conventions
| Aspect | Rule |
|---|---|
| Table name | snake_case of doctype: `LMS Course` → `lms_course`, `Has Role` → `has_role` |
| Standard columns | `name text PK`, `owner`, `creation timestamp(6)`, `modified timestamp(6)`, `modified_by`, `docstatus smallint`, `idx int` |
| Child table extra | `parent`, `parenttype`, `parentfield` + index `(parent)` |
| Singles | one table `singles(doctype, field, value text)`, same as Frappe |
| Check | `smallint NOT NULL DEFAULT 0`, JSON `0`/`1` |
| Int | `bigint` |
| Float, Percent, Rating | `double precision` |
| Currency | `numeric(21,9)`, JSON number |
| Date / Datetime / Time | `date` / `timestamp(6)` / `time(6)`, naive in the system timezone |
| JSON | `jsonb` |
| Text-like (Data, Link, Select, Small Text, Text, Long Text, Text Editor, Markdown Editor, HTML Editor, Code, Attach, Attach Image, Color, Dynamic Link, Password) | `text` (Password stored hashed/encrypted, never returned) |
| No column | Table, Table MultiSelect, Section/Column/Tab Break, HTML, Button, Heading |

### 3.3 Wire compatibility (the contract the frontend depends on)
| Concern | Frappe behaviour to reproduce |
|---|---|
| Method call | `GET|POST /api/method/<dotted.name>`; args from query string + JSON body + form body merged |
| Success | `200 {"message": <value>}`; `_server_messages` optional |
| Error | status from table below; body `{"exc_type": "...", "exception": "...", "_server_messages": "[\"{\\\"message\\\": \\\"...\\\"}\"]"}` |
| Datetime JSON | `"YYYY-MM-DD HH:MM:SS"` plus `".ffffff"` only when microseconds ≠ 0 (Python `str(datetime)`) |
| Date / Time JSON | `"YYYY-MM-DD"` / `"HH:MM:SS"` (with `.ffffff` only when microseconds ≠ 0) |
| Login | `POST /api/method/login` form `usr`,`pwd` → full body `{"message":"Logged In","home_page":"/lms","full_name":…}`; cookies `sid` (HttpOnly), `user_id`, `full_name`, `system_user` (`yes`/`no`), `user_image` |
| Guest | cookie `user_id=Guest` and no valid `sid` |
| CSRF | on cookie-authenticated non-GET requests, header `X-Frappe-CSRF-Token` must equal the session token; login is exempt |
| Boot | `index.html` keeps the Jinja `{% for key in boot %} window["{{ key }}"] = {{ boot[key] \| tojson }};` block emitted by frappe-ui's vite plugin; Go renders it with pongo2 (verified: pongo2 v6 renders this template with a custom `tojson` filter) |
| Realtime | Socket.IO v4 protocol, namespace `/<site_name>`, rooms `user:<name>`, `doctype:<DocType>`, events named as in Frappe |

| exc_type | HTTP |
|---|---|
| ValidationError, LinkExistsError, MandatoryError | 417 |
| AuthenticationError | 401 |
| PermissionError | 403 |
| DoesNotExistError | 404 |
| DuplicateEntryError | 409 |
| CSRFTokenError | 400 |
| NotImplementedError | 501 |
| (unhandled) | 500 |

## 4. Technology choices

| Need | Choice | Version | Why |
|---|---|---|---|
| Language | Go | 1.27 | installed toolchain (`go1.27.1`) |
| HTTP | Echo | v5.4.0 | `net/http` compatible, SSE-friendly, chosen earlier over Fiber |
| Postgres driver | pgx | v5.11.0 | native, fast, pool |
| Dynamic SQL | squirrel | v1.5.4 | safe builder for metadata-driven queries (`$n` placeholders) |
| System migrations | goose | v3.28.0 | embedded SQL for non-doctype tables (sessions, jobs) |
| Jobs + scheduler | in-process (`internal/jobs`) | — | periodic jobs replace the Frappe scheduler; outgoing mail is a Postgres outbox, so no Redis and no queue service (River was dropped: never needed) |
| Realtime | zishang520/socket.io servers/socket | v3.0.6 | Socket.IO v4 server in Go, compatible with `socket.io-client` 4.7 in the SPA |
| Templates | pongo2 | v6.1.0 | Jinja-like; renders frappe-ui boot block and email templates |
| Passwords | alexedwards/argon2id | v1.0.0 | greenfield, so no Frappe pbkdf2 compatibility needed |
| Mail | wneessen/go-mail | v0.8.1 | SMTP |
| i18n | leonelquinteros/gotext | v1.7.2 | reads the existing `.po` files |
| CLI | standard `flag` | — | three subcommands; no framework needed |
| Database | PostgreSQL | 17 (`pgvector/pgvector:pg17` image) | pgvector available for the AI module |
| Frontend package manager | pnpm | — | fork now detached from upstream; supersedes ADR-007 |

## 5. Repository layout

```

  go.mod                      module lms
  cmd/lms/main.go             subcommands: serve | migrate | user
  internal/
    app/                      wires every component; used by main and tests
    platform/                 shared dependency bag handed to every domain package's Register()
    config/ db/ actor/ compat/ document/ schema/ store/ perm/ hooks/ model/
    auth/ client/ files/ realtime/ jobs/ web/ i18n/ testutil/
    domain/<area>/            course, lesson, quiz, assignment, exercise, batch, program,
                              evaluation, certificate, user, settings, discussion, job,
                              payment, integration, notification, search, ai
  web/dist/                   vite build output (go:embed)
  migrations/                 goose SQL (system tables)
frontend/                     unchanged except §6
lms/                          Python reference implementation; read-only, deleted in P9
Makefile
```

## 6. Allowed frontend changes

| File | Change | Reason |
|---|---|---|
| `frontend/src/socket.js` | connect to `window.location.origin`, namespace `/${window.site_name}`; drop import of `sites/common_site_config.json` | that file exists only inside a Frappe bench |
| `frontend/vite.config.js` | `buildConfig` → `outDir: '../web/dist'`, `indexHtmlPath: '../web/dist/lms.html'`, `baseUrl: '/assets/lms/frontend/'`; drop `assertFrameworkUiLinked`; add dev proxy `'/socket.io'` (ws) → `http://127.0.0.1:8000`; `/scorm` proxy unchanged | no Frappe app dir to discover; socket now on the web port |
| `frontend/package.json` | `@framework/ui` → `link:./vendor/framework-ui`; build script `vite build --base=/assets/lms/frontend/` (drop `copy-html-entry`) | `@framework/ui` lived in the Frappe repo; `link:` (no dep install) is how it is consumed today |
| `frontend/vendor/framework-ui/` (new) | vendored copy of `frappe/frappe` `ui/` at commit `b87abaf90928515374710690ca146f23af4a624e` (MIT; Frappe's LICENSE copied in) | remove Frappe repo dependency |
| `frontend/pnpm-lock.yaml` (new), `frontend/yarn.lock` (removed), root `package.json` scripts (`yarn` → `pnpm`) | package manager switch | |

No change to components, pages, stores, or styles. Any further need for a frontend edit is a spec change and has to be raised for review.

The `/login` page is Frappe-rendered, not part of the SPA. The Go server renders its own login page with the same inputs: email/username and password. It posts to `/api/method/login`.

## 7. Security model (ported, not reinvented)
- `perm` evaluates JSON docperms exactly as Frappe does (role, permlevel, if_owner, ptype). It is checked against the `lms/tests/docperms.json` snapshot.
- Each `has_permission` and `permission_query_conditions` hook in `lms/hooks.py` becomes a Go function registered for its doctype. The child-row move gate (`CHILD_ROW_MOVE_GATE`) becomes a store-level guard.
- Generic `frappe.client.*` always goes through `perm`. Field names in `fields`, `filters`, and `order_by` are validated against meta, never interpolated.
- Fields with `permlevel ≥ 1` are stripped from reads and rejected on writes for users lacking that level.
- Guest surface is frozen by test against `lms/tests/guest_endpoints.txt`.
- License stays **AGPL-3.0** because the Go code is a port of AGPL code.

## 8. Testing
- Go tests use a real PostgreSQL: `LMS_TEST_DATABASE_URL` points to an admin connection, and `testutil.NewDB(t)` creates a throwaway database, syncs schema, and drops it on cleanup.
- Each Python security test gets a Go counterpart named after it (e.g. `test_quiz_answer_disclosure.py` → `domain/quiz/answer_disclosure_test.go`).
- Acceptance per sub-project: the Playwright specs that touch its pages pass against `make run`.
- Method inventory (`internal/compat/inventory.tsv`) lists all 173 methods the frontend and Python backend expose, each with phase and access. A test fails if a registered method is missing from it. Every inventoried method that is not registered yet answers `501` naming its phase.

## 9. Known gaps (accepted)
| Lost with Frappe | Replacement |
|---|---|
| Desk (`/app`, `/desk`) | redirect to `/lms`; admin work happens in the SPA Settings modal |
| Print Format editor for certificates (`CoursePublishSettings` opens `/app/print-format`) | built-in certificate HTML templates in `internal/domain/certificate/templates/`; editor link redirects to `/lms` |
| Web Page doctype editor (sidebar "Web Page" items) | sidebar supports Route/External items; Web Page items read from a minimal `web_page` table seeded via CLI |
| Data Import tool (`@framework/ui` DataImport) | P5 implements CSV import for the doctypes the page exposes |
| Raven | `lms.raven_provider.get_raven_setup` → `{"installed": false}` |
| "Desk" entry in the user dropdown (always rendered by `UserDropdown.vue`) | `/desk/*` redirects to `/lms`; `frappe.apps.get_apps` returns `[]` |

## 10. Sub-projects
P1 Foundation · P2 Courses & content · P3 Assessments · P4 Batches, programs, evaluation & certificates · P5 Users, community & settings · P6 Payments & integrations · P7 Jobs & notifications · P8 AI module · P9 Hardening, release & Frappe removal. Details and the endpoint-to-phase map are in `docs/superpowers/plans/2026-10-02-go-backend-roadmap.md`.
