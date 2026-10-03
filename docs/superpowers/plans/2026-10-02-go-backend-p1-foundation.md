# P1 Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A single Go binary that serves the unchanged LMS SPA shell against PostgreSQL. Covered: login/logout, boot data, sidebar, settings, translations, notifications, generic `frappe.client.*` CRUD with Frappe-equivalent permissions, file upload, realtime socket, and background jobs. Every not-yet-ported method answers `501`.

**Architecture:** Echo v5 server with a Frappe wire-compatibility layer (`compat`). The core is metadata-driven: the existing DocType JSON files define the Postgres schema (`schema`), feed a generic document store (`store`), and feed a permission engine (`perm`). Domain packages register lifecycle hooks and whitelisted methods through `platform.P`. Sessions live in Postgres, background work in River, realtime in an in-process Socket.IO server. The SPA is embedded with `go:embed` and its `index.html` is rendered with pongo2.

**Tech Stack:** Go 1.27, Echo v5.4.0, pgx v5.11.0, squirrel v1.5.4, goose v3.28.0, River v0.48.0, zishang520/socket.io v3.0.6, pongo2 v6.1.0, argon2id v1.0.0, gotext v1.7.2, PostgreSQL 17, pnpm, Playwright.

**Spec:** [`docs/superpowers/specs/2026-10-02-go-backend-design.md`](../specs/2026-10-02-go-backend-design.md) · **Roadmap:** [`2026-10-02-go-backend-roadmap.md`](./2026-10-02-go-backend-roadmap.md) · **Inventory:** [`2026-10-02-go-backend-inventory.tsv`](./2026-10-02-go-backend-inventory.tsv)

## Global Constraints

- Go module path `lms`, located at repo root. Go `1.27`. Tabs, `gofmt`, `golangci-lint run` clean.
- Dependencies pinned to exactly: `github.com/labstack/echo/v5 v5.4.0`, `github.com/jackc/pgx/v5 v5.11.0`, `github.com/Masterminds/squirrel v1.5.4`, `github.com/pressly/goose/v3 v3.28.0`, `github.com/riverqueue/river v0.48.0` (+ `riverdriver/riverpgxv5 v0.48.0`), `github.com/zishang520/socket.io/servers/socket/v3 v3.0.6` (+ `clients/socket/v3 v3.0.6` for tests), `github.com/flosch/pongo2/v6 v6.1.0`, `github.com/alexedwards/argon2id v1.0.0`, `github.com/leonelquinteros/gotext v1.7.2`. Test-only: `github.com/stretchr/testify` (latest v1). Nothing else without a spec change.
- PostgreSQL 17 from image `pgvector/pgvector:pg17`. Tests need `LMS_TEST_DATABASE_URL` (admin DSN). Without it they `t.Skip`, and CI always sets it.
- Config env vars (exact names): `LMS_DATABASE_URL` (required), `LMS_ADDR` (default `:8000`), `LMS_SITE_NAME` (default `lms.localhost`), `LMS_PATH` (default `lms`), `LMS_FILES_DIR` (default `./data/files`), `LMS_DEV` (`1` = serve SPA from disk, verbose errors), `LMS_COOKIE_SECURE` (`1` = Secure cookies).
- Wire format exactly as spec §3.3: `{"message": …}`, the exc_type → HTTP table, datetime `YYYY-MM-DD HH:MM:SS[.ffffff]`, Check fields as `0`/`1`, cookies `sid`, `user_id`, `full_name`, `system_user`, `user_image`.
- Never interpolate a client-supplied identifier into SQL. Field, table, and column names must come from `schema.Meta`, and values are always bound parameters.
- Frontend: only the files listed in spec §6 may change. Package manager pnpm.
- Roles: `Administrator`, `System Manager`, `Moderator`, `Course Creator`, `Batch Evaluator`, `LMS Student`, `Guest`, `All`. Administrator user bypasses every permission check.
- License AGPL-3.0 for repo root. The vendored `frontend/vendor/framework-ui` keeps its MIT LICENSE.
- Commits: Conventional Commits with scope (`feat(backend): …`, `test(backend): …`, `build(frontend): …`).

## Review Focus

1. **Unicode / punctuation in titles used as document names** (`LMS Category` named `field:category`, e.g. "Pengembangan Diri & Karier"). Expect the name stored verbatim, round-tripped through `frappe.client.get`, and found by `search_link`. Test in Task 6 (`TestInsertFieldNamingKeepsUnicode`).
2. **`filters` sent as a JSON string vs an object vs a list of triples**, and `fields` sent as a JSON string. The frontend sends all forms (`filters: JSON.stringify(props.filters)` in Link.vue). Expect identical results. Test in Task 7 (`TestGetListFilterShapes`).
3. **Expired or deleted session cookie on a page load.** Expect Guest boot (`user_id=Guest` cookie reset) and a redirect to `/login` only when `allow_guest_access` is off, never a 500. Test in Task 11 (`TestStaleSidBecomesGuest`).
4. **Upload of a file whose name contains path separators or `..`**, and an over-size file. Expect a sanitised name inside `LMS_FILES_DIR`, nothing written outside it, and `413` above 25 MB. Test in Task 13 (`TestUploadRejectsTraversal`, `TestUploadTooLarge`).
5. **Concurrent first login + boot render** (two tabs). Expect a single CSRF token per session and no duplicate session rows. Test in Task 11 (`TestCSRFTokenStableAcrossRequests`).

---

## File Structure

```

  go.mod  go.sum  .golangci.yml
  cmd/lms/main.go                        # serve | migrate | user add
  migrations/
    00001_sessions.sql                   # sessions table
    embed.go
  internal/
    config/config.go                     # Config struct, Load()
    db/db.go                             # pgxpool open, goose migrate, River migrate
    testutil/db.go                       # NewDB(t) throwaway database
    compat/
      errors.go  errors_test.go          # *Error, exc_type→HTTP, constructors
      response.go response_test.go       # envelope, JSON value encoding (dates)
      args.go     args_test.go           # merge query/form/JSON args; typed getters
      registry.go registry_test.go       # Method registry, dispatch handler, inventory check
      inventory.tsv                      # copy of plan inventory
    actor/actor.go                       # Actor{User, Roles}, context helpers
    document/document.go                 # Doc type (map + helpers)
    schema/
      meta.go  load.go  load_test.go     # DocType/Field/DocPerm structs, Registry, Load(fs)
      columns.go columns_test.go         # fieldtype → pg column, table names
      sync.go  sync_test.go              # DDL create/alter
      doctypes/lms/*.json                # 72 files copied from lms/**/doctype
      doctypes/core/*.json               # User, Has Role, Role, File, Notification Log,
                                         # Website Settings, System Settings, Web Page
      embed.go
    store/
      store.go  get.go  list.go  write.go  naming.go  singles.go
      store_test.go list_test.go naming_test.go
    perm/
      perm.go  perm_test.go              # docperm evaluation, if_owner, permlevel
      hooks.go                           # HasPermission / QueryCondition registries
      snapshot_test.go                   # vs lms/tests/docperms.json
      pairs_test.go                      # every has_permission hook has a query hook
    hooks/hooks.go hooks_test.go         # doc lifecycle event bus
    model/model.go model_test.go         # perm-checked Get/List/Insert/Update/Delete
    auth/
      password.go session.go login.go middleware.go
      auth_test.go
    client/client.go client_test.go      # frappe.client.*, search_link
    files/files.go files_test.go         # upload_file, /files, /private/files
    realtime/realtime.go realtime_test.go
    jobs/jobs.go jobs_test.go
    i18n/i18n.go i18n_test.go
    web/
      boot.go boot_test.go spa.go login_page.go login.html
      redirects.go
    platform/platform.go                 # P struct passed to domain Register()
    domain/shell/
      shell.go shell_test.go             # P1 shell methods (§Task 14)
      seed.go                            # roles, Administrator, fixtures, settings defaults
    app/app.go app_test.go               # New(cfg) *App, wires everything
  web/dist/.gitkeep                      # vite output target (gitignored contents)
  web/embed.go
compose.yaml
Makefile
e2e/shell.spec.ts
.github/workflows/backend.yml
```

---

### Task 1: Module, config, database bootstrap

**Files:**
- Create: `go.mod`, `.golangci.yml`, `internal/config/config.go`, `internal/db/db.go`, `migrations/00001_sessions.sql`, `migrations/embed.go`, `internal/testutil/db.go`, `compose.yaml`, `Makefile`, `.gitignore` (append)
- Test: `internal/config/config_test.go`, `internal/db/db_test.go`

**Interfaces:**
- Produces:
  - `config.Config{DatabaseURL, Addr, SiteName, LMSPath, FilesDir string; Dev, CookieSecure bool; DistFS fs.FS}`; `config.Load() (config.Config, error)`, which errors when `LMS_DATABASE_URL` is empty. `DistFS` is not read from env; nil means "use the embedded SPA", and tests inject a fixture.
  - `db.Open(ctx context.Context, url string) (*pgxpool.Pool, error)`
  - `db.Migrate(ctx context.Context, pool *pgxpool.Pool) error`, which runs goose (embedded `migrations/`) then River's migrator to latest.
  - `testutil.NewDB(t *testing.T) *pgxpool.Pool`, which creates database `lms_test_<random hex 8>` from `LMS_TEST_DATABASE_URL`, runs `db.Migrate`, and drops it in `t.Cleanup`. It calls `t.Skip("LMS_TEST_DATABASE_URL not set")` if the variable is unset.

- [ ] **Step 1: Scaffold.** At repo root run `go mod init lms && go mod edit -go=1.27`, then `go get` each dependency at the exact Global Constraints version.

`compose.yaml`:
```yaml
services:
  postgres:
    image: pgvector/pgvector:pg17
    environment: { POSTGRES_USER: lms, POSTGRES_PASSWORD: lms, POSTGRES_DB: lms }
    ports: ["5433:5432"]
    volumes: [pgdata:/var/lib/postgresql/data]
volumes: { pgdata: {} }
```
`Makefile` targets: `db` (`docker compose up -d postgres`), `test` (`LMS_TEST_DATABASE_URL=postgres://lms:lms@localhost:5433/postgres?sslmode=disable go test ./...`), `frontend` (`cd frontend && pnpm install && pnpm build`), `build` (`frontend` then `go build -o ../bin/lms ./cmd/lms`), `run` (`build` then `LMS_DATABASE_URL=postgres://lms:lms@localhost:5433/lms?sslmode=disable ./bin/lms serve`), `lint` (`golangci-lint run`).
Append `bin/`, `web/dist/*`, `!web/dist/.gitkeep`, and `data/` to `.gitignore`.

`migrations/00001_sessions.sql`:
```sql
-- +goose Up
CREATE TABLE sessions (
  sid text PRIMARY KEY,
  user_name text NOT NULL,
  csrf_token text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_seen timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_name);
-- +goose Down
DROP TABLE sessions;
```

- [ ] **Step 2: Write failing tests**

```go
func TestLoadRequiresDatabaseURL(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "")
	_, err := config.Load()
	require.ErrorContains(t, err, "LMS_DATABASE_URL")
}
func TestLoadDefaults(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8000", c.Addr)
	require.Equal(t, "lms.localhost", c.SiteName)
	require.Equal(t, "lms", c.LMSPath)
	require.Equal(t, "./data/files", c.FilesDir)
}
func TestMigrateCreatesSessionsAndRiver(t *testing.T) {
	pool := testutil.NewDB(t)
	var n int
	require.NoError(t, pool.QueryRow(context.Background(),
		`select count(*) from information_schema.tables where table_name in ('sessions','river_job')`).Scan(&n))
	require.Equal(t, 2, n)
}
```

- [ ] **Step 3: Run** `make db && make test`. Expected: FAIL (`undefined: config.Load`).
- [ ] **Step 4: Implement** `config.Load`, `db.Open`, `db.Migrate`, and `testutil.NewDB`. Get River's migrator via `rivermigrate.New(riverpgxv5.New(pool), nil)` and call `.Migrate(ctx, rivermigrate.DirectionUp, nil)`. Goose uses `goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), migrations.FS)`.
- [ ] **Step 5: Run** `make test`. Expected: PASS.
- [ ] **Step 6: Commit** `build(backend): scaffold Go module, config and Postgres bootstrap`

---

### Task 2: Frappe wire protocol — errors, envelope, value encoding, args

**Files:**
- Create: `internal/compat/errors.go`, `response.go`, `args.go`
- Test: `internal/compat/errors_test.go`, `response_test.go`, `args_test.go`

**Interfaces:**
- Produces:
  - `type Error struct{ ExcType string; Status int; Messages []string }` implementing `error`
  - Constructors, each `func(format string, a ...any) *Error`: `Validation`, `Permission`, `NotFound`, `Duplicate`, `Authentication`, `LinkExists`, `Mandatory`, `CSRF`, `NotImplemented`. They map to exc_type `ValidationError`/417, `PermissionError`/403, `DoesNotExistError`/404, `DuplicateEntryError`/409, `AuthenticationError`/401, `LinkExistsError`/417, `MandatoryError`/417, `CSRFTokenError`/400, `NotImplementedError`/501.
  - `compat.WriteError(c *echo.Context, err error, dev bool) error`. A non-`*Error` becomes 500 `exc_type:"InternalServerError"` with message `"Internal Server Error"`. When `dev` is true, the Go error string goes in `exception`.
  - `compat.WriteMessage(c *echo.Context, v any) error` writes `200 {"message": v}`, omitting the key when `v == nil`. It encodes `time.Time` values via the `compat.Datetime`, `compat.Date`, and `compat.Time` wrapper types.
  - `type Datetime time.Time`, `type Date time.Time`, `type Time time.Duration`, each with `MarshalJSON`.
  - `type Args map[string]any`; `compat.ParseArgs(c *echo.Context) (Args, error)` merges query + form + JSON body (later sources override earlier).
  - Getters: `(Args) String(k string) string`, `StringPtr(k) *string`, `Int(k string, def int) int`, `Bool(k string) bool`, `JSON(k string, dst any) error`. `JSON` accepts either an already-decoded value or a JSON-encoded string.

- [ ] **Step 1: Write failing tests**

```go
func TestErrorBody(t *testing.T) {
	rec := httptest.NewRecorder(); c := echo.New().NewContext(httptest.NewRequest("POST", "/", nil), rec)
	_ = compat.WriteError(c, compat.Permission("Not permitted: %s", "LMS Course"), false)
	require.Equal(t, 403, rec.Code)
	var body map[string]any; _ = json.Unmarshal(rec.Body.Bytes(), &body)
	require.Equal(t, "PermissionError", body["exc_type"])
	var msgs []string; _ = json.Unmarshal([]byte(body["_server_messages"].(string)), &msgs)
	var first map[string]any; _ = json.Unmarshal([]byte(msgs[0]), &first)
	require.Equal(t, "Not permitted: LMS Course", first["message"])
}
func TestUnknownErrorIs500(t *testing.T) { /* errors.New("boom") → 500, exc_type InternalServerError, no "boom" in body when dev=false */ }
func TestDatetimeEncoding(t *testing.T) {
	b, _ := json.Marshal(compat.Datetime(time.Date(2026, 10, 2, 9, 5, 7, 0, time.UTC)))
	require.Equal(t, `"2026-10-02 09:05:07"`, string(b))
	b, _ = json.Marshal(compat.Datetime(time.Date(2026, 10, 2, 9, 5, 7, 123456000, time.UTC)))
	require.Equal(t, `"2026-10-02 09:05:07.123456"`, string(b))
	b, _ = json.Marshal(compat.Date(time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)))
	require.Equal(t, `"2026-10-02"`, string(b))
	b, _ = json.Marshal(compat.Time(9*time.Hour + 30*time.Minute))
	require.Equal(t, `"09:30:00"`, string(b))
}
func TestParseArgsMergesQueryAndJSON(t *testing.T) {
	req := httptest.NewRequest("POST", "/x?doctype=A&limit=5", strings.NewReader(`{"doctype":"B","filters":"{\"a\":1}"}`))
	req.Header.Set("Content-Type", "application/json")
	c := echo.New().NewContext(req, httptest.NewRecorder())
	a, err := compat.ParseArgs(c); require.NoError(t, err)
	require.Equal(t, "B", a.String("doctype")); require.Equal(t, 5, a.Int("limit", 0))
	var f map[string]int; require.NoError(t, a.JSON("filters", &f)); require.Equal(t, 1, f["a"])
}
func TestParseArgsForm(t *testing.T) { /* application/x-www-form-urlencoded usr=a&pwd=b → String works */ }
```

- [ ] **Step 2: Run** `go test ./internal/compat/`. Expected: FAIL.
- [ ] **Step 3: Implement.** `_server_messages` is a JSON string of an array of JSON strings `{"message": m, "indicator": "red"}`, the same as Frappe's double encoding.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(backend): Frappe wire protocol errors, envelope and args`

---

### Task 3: DocType metadata — load JSON, core doctypes, column mapping

**Files:**
- Create: `internal/schema/meta.go`, `load.go`, `columns.go`, `embed.go`
- Create: `internal/schema/doctypes/lms/` (copy) and `internal/schema/doctypes/core/*.json` (author)
- Test: `internal/schema/load_test.go`, `columns_test.go`

**Interfaces:**
- Produces:
  - `type Field struct{ Fieldname, Fieldtype, Label, Options, Default string; Reqd, Unique, Hidden, ReadOnly bool; Permlevel int }` (JSON tags as in Frappe: `reqd`, `unique`, `permlevel`, … as 0/1 ints)
  - `type DocPerm struct{ Role string; Permlevel int; IfOwner bool; Read, Write, Create, Delete, Submit, Cancel, Amend, Share, Report, Export, Import, Print, Email, Select bool }`
  - `type DocType struct{ Name, Module, Autoname, NamingRule, TitleField, SearchFields, SortField, SortOrder string; IsTable, IsSingle, ShowTitleFieldInLink bool; Fields []Field; Permissions []DocPerm }`
  - `(*DocType) Field(name string) (Field, bool)`, `(*DocType) DataFields() []Field` (fields that have a column), `(*DocType) TableFields() []Field` (`Table`, `Table MultiSelect`)
  - `type Registry struct{…}`; `schema.Load(fsys fs.FS) (*Registry, error)` reads `doctypes/**/*.json` where `"doctype":"DocType"`.
  - `(*Registry) Get(name string) (*DocType, bool)`, `(*Registry) MustGet(name string) *DocType`, `(*Registry) All() []*DocType` (sorted by name)
  - `schema.TableName(doctype string) string` lowercases and replaces every run of non-alphanumerics with `_`, trimming underscores: `"LMS Course"`→`lms_course`, `"Has Role"`→`has_role`.
  - `schema.ColumnType(fieldtype string) (pgType string, hasColumn bool)`, following spec §3.2.
  - `schema.StandardColumns` = ordered `name text primary key, owner text, creation timestamp(6), modified timestamp(6), modified_by text, docstatus smallint not null default 0, idx bigint not null default 0`; `schema.ChildColumns` = `parent text, parenttype text, parentfield text`.
  - `schema.Embedded` (`embed.FS` with `doctypes/`)

Core doctypes to author. Field lists are exact; permissions are as listed.
- `User` (`autoname: field:email`, `title_field: full_name`): `email Data reqd unique`, `first_name Data`, `last_name Data`, `full_name Data`, `username Data unique`, `user_image Attach Image`, `enabled Check default 1`, `user_type Select "System User\nWebsite User" default Website User`, `language Data`, `time_zone Data`, `bio Small Text`, `last_login Datetime`, `onboarding_status Small Text`, `roles Table "Has Role"`, plus the 30 fields from `lms/fixtures/custom_field.json` with their fieldtype/options verbatim. Perms: System Manager all; Course Creator, Moderator, Batch Evaluator `read select` level 0 (Moderator also `write create`); System Manager level 1 `read write`; All `read` `if_owner` + `write` `if_owner`.
- `Has Role` (istable): `role Link Role`.
- `Role` (`autoname: field:role_name`): `role_name Data reqd unique`, `desk_access Check`, `disabled Check`. Perms: System Manager all; All `read`.
- `File` (`autoname: hash`): `file_name Data`, `file_url Code`, `is_private Check`, `file_size Int`, `content_hash Data`, `folder Data`, `attached_to_doctype Link DocType`, `attached_to_name Data`, `attached_to_field Data`. Perms: System Manager all; All `read create` + `write delete if_owner`.
- `Notification Log` (`autoname: hash`): `subject Text`, `for_user Link User`, `from_user Link User`, `type Select "Mention\nEnergy Point\nAssignment\nShare\nAlert"`, `document_type Link DocType`, `document_name Data`, `email_content Text Editor`, `link Data`, `read Check`. Perms: System Manager all; All `read write delete if_owner`. The owner concept here is `for_user`, implemented as a perm hook in Task 14.
- `Website Settings` (issingle): `app_name Data`, `app_logo Attach Image`, `banner_image Attach Image`, `footer_logo Attach Image`, `favicon Attach Image`. Perms: System Manager all; Moderator `read write`; All `read`.
- `System Settings` (issingle): `language Data default en`, `time_zone Data default Asia/Jakarta`, `date_format Select "dd-mm-yyyy\nmm-dd-yyyy\nyyyy-mm-dd\ndd/mm/yyyy\nmm/dd/yyyy\ndd.mm.yyyy" default dd-mm-yyyy`, `default_app Data default lms`, `max_signups_allowed_per_hour Int default 300`. Perms: System Manager all.
- `Web Page` (`autoname: hash`): `title Data reqd`, `route Data unique`, `published Check`, `main_section Text Editor`. Perms: System Manager all; Moderator all; All `read`.

- [ ] **Step 1: Copy LMS doctypes.** `find lms -path '*/doctype/*/*.json' -exec sh -c 'grep -q "\"doctype\": \"DocType\"" "$1" && cp "$1" internal/schema/doctypes/lms/' _ {} \;` (then verify 72 files). Author the 8 core JSON files above in the same format.
- [ ] **Step 2: Write failing tests**

```go
func TestLoadAllDocTypes(t *testing.T) {
	r, err := schema.Load(schema.Embedded); require.NoError(t, err)
	require.Len(t, r.All(), 80) // 72 lms + 8 core
	c := r.MustGet("LMS Course")
	f, ok := c.Field("published"); require.True(t, ok); require.Equal(t, "Check", f.Fieldtype)
	require.True(t, r.MustGet("LMS Settings").IsSingle)
	require.True(t, r.MustGet("Course Instructor").IsTable)
}
func TestEveryLinkTargetExistsOrIsDeferred(t *testing.T) {
	// Link/Table targets must resolve, except the deferred core doctypes listed in the roadmap.
	deferred := map[string]bool{"Address": true, "Country": true, "Currency": true, "DocType": true,
		"Email Template": true, "Event": true, "Google Calendar": true, "Print Format": true}
	r, _ := schema.Load(schema.Embedded)
	for _, dt := range r.All() { for _, f := range dt.Fields {
		if f.Fieldtype == "Link" || f.Fieldtype == "Table" || f.Fieldtype == "Table MultiSelect" {
			_, ok := r.Get(f.Options); require.Truef(t, ok || deferred[f.Options], "%s.%s → %s", dt.Name, f.Fieldname, f.Options)
		}}}
}
func TestTableName(t *testing.T) {
	require.Equal(t, "lms_course", schema.TableName("LMS Course"))
	require.Equal(t, "has_role", schema.TableName("Has Role"))
	require.Equal(t, "lms_quiz_violation_log", schema.TableName("LMS Quiz Violation Log"))
}
func TestColumnType(t *testing.T) {
	for ft, want := range map[string]string{"Check": "smallint", "Int": "bigint", "Float": "double precision",
		"Currency": "numeric(21,9)", "Date": "date", "Datetime": "timestamp(6)", "Time": "time(6)",
		"Data": "text", "Link": "text", "Text Editor": "text", "JSON": "jsonb", "Rating": "double precision"} {
		got, ok := schema.ColumnType(ft); require.True(t, ok); require.Equal(t, want, got, ft)
	}
	for _, ft := range []string{"Table", "Table MultiSelect", "Section Break", "Column Break", "Tab Break", "HTML", "Button"} {
		_, ok := schema.ColumnType(ft); require.False(t, ok, ft)
	}
}
```

- [ ] **Step 3: Run.** Expected: FAIL. **Step 4: Implement.** Frappe JSON booleans are `0/1` ints; decode into `bool` with a small `intBool` type. **Step 5: Run.** Expected: PASS.
- [ ] **Step 6: Commit** `feat(backend): load DocType metadata from JSON`

---

### Task 4: Schema sync (DDL)

**Files:**
- Create: `internal/schema/sync.go`
- Test: `internal/schema/sync_test.go`

**Interfaces:**
- Consumes: `schema.Registry`, `testutil.NewDB`
- Produces: `schema.Sync(ctx context.Context, pool *pgxpool.Pool, r *Registry) error`. It creates table `singles(doctype text, field text, value text, primary key(doctype, field))`. For each non-single doctype it runs `CREATE TABLE IF NOT EXISTS` with standard (+child) columns and data columns, then `ALTER TABLE ADD COLUMN IF NOT EXISTS` for missing ones. It adds a unique index for `unique` fields, an index on `parent` for child tables, and indexes on `modified` and `creation`. It is idempotent and never drops anything. Check columns are `smallint NOT NULL DEFAULT <default or 0>`. All identifiers are quoted via `pgx.Identifier{…}.Sanitize()`.

- [ ] **Step 1: Write failing tests**

```go
func TestSyncCreatesTablesAndIsIdempotent(t *testing.T) {
	pool := testutil.NewDB(t); r, _ := schema.Load(schema.Embedded); ctx := context.Background()
	require.NoError(t, schema.Sync(ctx, pool, r))
	require.NoError(t, schema.Sync(ctx, pool, r))
	var cols []string
	rows, _ := pool.Query(ctx, `select column_name from information_schema.columns where table_name='course_instructor' order by column_name`)
	for rows.Next() { var c string; _ = rows.Scan(&c); cols = append(cols, c) }
	require.Subset(t, cols, []string{"name", "parent", "parenttype", "parentfield", "instructor", "idx"})
}
func TestSyncAddsNewColumn(t *testing.T) {
	// load registry, Sync, append Field{Fieldname:"x_new",Fieldtype:"Data"} to LMS Category in memory, Sync again,
	// assert column x_new exists on lms_category.
}
func TestSyncSkipsSingles(t *testing.T) { /* no table "lms_settings"; table "singles" exists */ }
```

- [ ] **Step 2–5:** Run (FAIL) → implement → run (PASS).
- [ ] **Step 6: Commit** `feat(backend): sync Postgres schema from DocType metadata`

---

### Task 5: Actor and document types

**Files:**
- Create: `internal/actor/actor.go`, `internal/document/document.go`
- Test: `internal/document/document_test.go`

**Interfaces:**
- Produces:
  - `type actor.Actor struct{ User string; Roles []string }`; `actor.Guest = Actor{User:"Guest", Roles:[]string{"Guest"}}`; `actor.System = Actor{User:"Administrator", Roles:[]string{"Administrator","System Manager"}}`
  - `(Actor) HasRole(r string) bool` (true for every role when `User=="Administrator"`), `(Actor) IsAdmin() bool`, `(Actor) IsGuest() bool`
  - `actor.With(ctx, a Actor) context.Context`, `actor.From(ctx) Actor` (Guest when absent)
  - `type document.Doc map[string]any` with methods `Doctype() string` (key `"doctype"`), `Name() string`, `Str(k) string`, `Int(k) int64`, `Bool(k) bool` (true for 1/"1"/true), `Children(field string) []Doc` (from `[]any` / `[]Doc` / `[]map[string]any`), `Clone() Doc`

- [ ] **Steps:** tests for `Bool` on `1`, `int64(1)`, `"1"`, `true`, `0`; `Children` on JSON-decoded `[]any`; `HasRole` for Administrator → FAIL → implement → PASS → commit `feat(backend): actor and document types`.

---

### Task 6: Generic store — get, insert, update, delete, singles, naming

**Files:**
- Create: `internal/store/store.go`, `get.go`, `write.go`, `naming.go`, `singles.go`
- Test: `internal/store/store_test.go`, `naming_test.go`

**Interfaces:**
- Consumes: `schema.Registry`, `document.Doc`, `actor.Actor`
- Produces:
  - `type DB interface{ Exec/Query/QueryRow (pgx signatures) }`, satisfied by both `*pgxpool.Pool` and `pgx.Tx`
  - `store.New(r *schema.Registry) *Store`
  - `(*Store) Get(ctx, q DB, doctype, name string) (document.Doc, error)` returns the row plus child tables (each ordered by `idx`), keyed by fieldname. It sets `"doctype"`, and for children also `"doctype"` (the child doctype), `parent`, `parenttype`, `parentfield`. It returns `compat.NotFound("%s %s not found", doctype, name)` when missing. For singles it reads `singles` rows and casts each value by fieldtype; missing fields get the field `Default`.
  - `(*Store) Insert(ctx, q DB, a actor.Actor, d document.Doc) (document.Doc, error)` fills standard columns (`owner=a.User`, `creation=modified=now()`, `modified_by`, `docstatus=0`), applies field defaults to absent fields, assigns the name (below), inserts children with `parent`/`parenttype`/`parentfield`/`idx` (1-based) and hash names, and rejects unknown fieldnames with `compat.Validation("Unknown field %s", f)`. Mandatory fields (`reqd`) that are empty fail with `compat.Mandatory("%s: %s is mandatory", doctype, label)`. A unique violation (pg code `23505`) becomes `compat.Duplicate`.
  - `(*Store) Update(ctx, q DB, a actor.Actor, doctype, name string, values document.Doc) (document.Doc, error)` sets only the given scalar fields plus `modified`/`modified_by`. If a Table field is present, it replaces that child set: rows with an existing `name` belonging to this parent are updated, others inserted, missing ones deleted. A child row naming a `name` that belongs to another parent → `compat.Permission("Row %s does not belong to %s %s", …)`. That is the child-row move gate, enforced in the store. For singles it upserts `singles`.
  - `(*Store) Delete(ctx, q DB, doctype, name string) error` deletes children first. When another doctype has a Link to this one and a row references it → `compat.LinkExists("Cannot delete %s %s: linked with %s %s", …)`.
  - `(*Store) Rename(ctx, q DB, doctype, old, new string) error` updates the PK and every Link column across the registry that points to this doctype, plus child `parent` columns.
  - `store.NewName(ctx, q DB, dt *schema.DocType, d document.Doc) (string, error)`. Rules: an explicit `d["name"]` wins when `autoname` is empty or `prompt`. `hash` → 10 lowercase hex chars. `autoincrement` → `nextval` of sequence `<table>_name_seq` as a decimal string (created by Sync for those doctypes). `field:<f>` → value of `f` trimmed. `format:<pattern>` replaces `{field}`, `{YYYY}`, `{MM}`, `{DD}`, and `{#####}` (zero-padded counter from table `series(name text pk, current bigint)` keyed by the prefix before `{#`). Empty autoname with no explicit name → hash. The `LMS Course` slug naming (Python `autoname`) is a domain hook in P2, not here.

- [ ] **Step 1: Write failing tests** (each uses `testutil.NewDB` + `schema.Sync`)

```go
func TestInsertGetRoundTripWithChildren(t *testing.T) {
	d := document.Doc{"doctype": "LMS Course", "title": "Go 101", "name": "go-101",
		"instructors": []any{map[string]any{"instructor": "a@x.com"}}}
	_, err := st.Insert(ctx, pool, actor.System, d); require.NoError(t, err)
	got, err := st.Get(ctx, pool, "LMS Course", "go-101"); require.NoError(t, err)
	require.Equal(t, "Go 101", got.Str("title"))
	kids := got.Children("instructors"); require.Len(t, kids, 1)
	require.Equal(t, "a@x.com", kids[0].Str("instructor")); require.Equal(t, int64(1), kids[0].Int("idx"))
	require.Equal(t, "Administrator", got.Str("owner"))
}
func TestInsertFieldNamingKeepsUnicode(t *testing.T) {
	_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "Pengembangan Diri & Karier"})
	require.NoError(t, err)
	_, err = st.Get(ctx, pool, "LMS Category", "Pengembangan Diri & Karier"); require.NoError(t, err)
}
func TestInsertDuplicateIs409(t *testing.T) { /* insert same category twice → *compat.Error ExcType DuplicateEntryError */ }
func TestInsertUnknownFieldRejected(t *testing.T) { /* "nope": 1 → ValidationError */ }
func TestInsertMandatory(t *testing.T) { /* LMS Course without title → MandatoryError */ }
func TestUpdateChildRowMoveRefused(t *testing.T) {
	// course A has instructor row r1; Update course B with instructors=[{"name": r1, "instructor": "x"}] → PermissionError; r1.parent still A.
}
func TestDeleteLinked(t *testing.T) { /* LMS Category referenced by LMS Course.category → LinkExistsError */ }
func TestSingles(t *testing.T) {
	got, _ := st.Get(ctx, pool, "LMS Settings", "LMS Settings")
	require.Equal(t, int64(30), got.Int("lesson_dwell_time")) // JSON default "30"
	_, err := st.Update(ctx, pool, actor.System, "LMS Settings", "LMS Settings", document.Doc{"lesson_dwell_time": 45})
	require.NoError(t, err)
	got, _ = st.Get(ctx, pool, "LMS Settings", "LMS Settings"); require.Equal(t, int64(45), got.Int("lesson_dwell_time"))
}
func TestNamingFormatSeries(t *testing.T) {
	// LMS Assignment Submission autoname "format: ASG-SUB-{#####}" → "ASG-SUB-00001", then "ASG-SUB-00002"
}
func TestNamingAutoincrement(t *testing.T) { /* Batch Course → "1", "2" */ }
func TestRenameUpdatesLinks(t *testing.T) { /* rename LMS Category X→Y; LMS Course.category follows */ }
```

- [ ] **Step 2–5:** Run (FAIL) → implement → run (PASS). Note: `format: ASG-SUB-{#####}` has a leading space after `format:`, so trim it.
- [ ] **Step 6: Commit** `feat(backend): generic document store with naming, children and singles`

---

### Task 7: Generic list queries

**Files:**
- Create: `internal/store/list.go`
- Test: `internal/store/list_test.go`

**Interfaces:**
- Produces:
  - `type Filter struct{ Field, Op string; Value any }`
  - `store.ParseFilters(dt *schema.DocType, raw any) ([]Filter, error)` accepts `map[string]any` (value scalar → `=`; value `[op, v]` → op), `[]any` of `[field, op, value]` or `[doctype, field, op, value]`, and a JSON string of either form. Ops: `=`, `!=`, `>`, `<`, `>=`, `<=`, `like`, `not like`, `in`, `not in`, `is` (value `"set"`/`"not set"`), `between` (2-element list). Unknown field or op → `compat.Validation`.
  - `type ListQuery struct{ Doctype string; Fields []string; Filters, OrFilters []Filter; OrderBy string; Start, Limit int; Parent string; Where sq.Sqlizer }`. `Limit` 0 means unlimited. `Where` is the extra permission predicate from Task 8.
  - `store.ParseFields(dt, raw any) ([]string, error)` accepts `"*"`, `["*"]`, `["name","title"]`, or a JSON string. It validates names against meta plus the standard columns. `count(name) as count`-style expressions are rejected.
  - `store.ParseOrderBy(dt, raw string) (string, error)` accepts `"<field> [asc|desc]"` comma lists, and the `\`tabX\`.field desc` form is normalised. Default is `<sort_field> <sort_order>` from meta, else `modified desc`.
  - `(*Store) List(ctx, q DB, lq ListQuery) ([]document.Doc, error)` (scalar fields only, never children)
  - `(*Store) Count(ctx, q DB, lq ListQuery) (int64, error)`
- `like` is case-insensitive (`ILIKE`). That matches MariaDB's `utf8mb4_unicode_ci` behaviour, which the frontend relies on for search. `=` on text stays case-sensitive.

- [ ] **Step 1: Write failing tests**

```go
func TestGetListFilterShapes(t *testing.T) {
	// seed 3 categories: "Web Development", "Business", "Design"
	shapes := []any{
		map[string]any{"category": []any{"like", "%web%"}},
		[]any{[]any{"category", "like", "%web%"}},
		[]any{[]any{"LMS Category", "category", "like", "%web%"}},
		`{"category": ["like", "%web%"]}`,
	}
	for _, s := range shapes {
		f, err := store.ParseFilters(dt, s); require.NoError(t, err)
		rows, err := st.List(ctx, pool, store.ListQuery{Doctype: "LMS Category", Fields: []string{"name"}, Filters: f})
		require.NoError(t, err); require.Len(t, rows, 1); require.Equal(t, "Web Development", rows[0].Name())
	}
}
func TestListRejectsUnknownField(t *testing.T) { /* fields ["name; drop table x"] → ValidationError */ }
func TestListOrderLimitStart(t *testing.T) { /* order_by "category asc", start 1, limit 1 → "Design" */ }
func TestListInAndIsSet(t *testing.T) { /* in ["Business","Design"] → 2; is "not set" on published → all */ }
func TestCount(t *testing.T) { /* 3 */ }
func TestListChildByParent(t *testing.T) { /* LMS Program Member with Parent:"P1" returns only P1 rows */ }
```

- [ ] **Step 2–5:** FAIL → implement with `sq.StatementBuilder.PlaceholderFormat(sq.Dollar)` → PASS.
- [ ] **Step 6: Commit** `feat(backend): metadata-validated list and count queries`

---

### Task 8: Permission engine + hooks registry + docperm snapshot test

**Files:**
- Create: `internal/perm/perm.go`, `hooks.go`
- Test: `internal/perm/perm_test.go`, `snapshot_test.go`, `pairs_test.go`
- Copy: `lms/tests/docperms.json` → `internal/perm/testdata/docperms.json`

**Interfaces:**
- Consumes: `schema.Registry`, `actor.Actor`, `document.Doc`
- Produces:
  - `type PType string`, with consts `Read, Write, Create, Delete, Share, Report, Export, Select, Print, Email`
  - `type Engine struct{…}`; `perm.New(r *schema.Registry) *Engine`
  - `(*Engine) RolePerms(dt *schema.DocType, a actor.Actor, level int) map[PType]bool` (union over the actor's roles + `All`, the `Guest` role for guests; `if_owner` rows are tracked separately)
  - `(*Engine) Can(ctx, a actor.Actor, doctype string, pt PType, doc document.Doc) bool`. Order: admin → true. Then role perms at level 0; if only granted by `if_owner` rows, require `doc["owner"] == a.User` (when `doc == nil`, an `if_owner` grant counts as allowed at doctype level). Then the registered `HasPermission` hook, if any, must also return true. Child doctypes defer to the parent doctype with `Write` for create/write/delete and `Read` for read.
  - `(*Engine) Levels(dt *schema.DocType, a actor.Actor, pt PType) map[int]bool` (permlevels where the actor has `pt`)
  - `(*Engine) FilterFields(dt, a, doc document.Doc) document.Doc` drops fields whose permlevel is not readable.
  - `(*Engine) CheckWritableFields(dt, a, values document.Doc) error`. Writing a field at a non-writable level → `compat.Permission("Not allowed to set %s", f)`.
  - `(*Engine) ListWhere(ctx, a actor.Actor, doctype string) (sq.Sqlizer, error)`. It returns nil if unrestricted. If the actor has read only via `if_owner`, it returns `owner = a.User`. AND-ed with the registered `QueryCondition` hook. If the actor has no read at all, it returns `compat.Permission`.
  - Hook registries: `(*Engine) RegisterHasPermission(doctype string, fn func(ctx context.Context, a actor.Actor, doc document.Doc, pt PType) bool)`, `(*Engine) RegisterQueryCondition(doctype string, fn func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error))`, `(*Engine) HookedDoctypes() (has, query []string)`
  - `(*Engine) DocPermissions(ctx, a, doctype string, doc document.Doc) map[string]int` (`{"read":1,"write":0,…}` for the ten ptypes, used by `get_doc_permissions_many`)

- [ ] **Step 1: Write failing tests**

```go
func TestSnapshotMatchesFrappeDocperms(t *testing.T) {
	// Port of lms/tests/test_docperm_snapshot.py.
	// Build {doctype: {"Role#level[#if_owner]": [sorted ptypes ∈ read,write,create,delete,submit,cancel,amend,share,report,export]}}
	// for roles Batch Evaluator, Course Creator, LMS Student, Moderator over LMS doctypes only; compare with testdata/docperms.json.
}
func TestIfOwner(t *testing.T) {
	// LMS Student on LMS Enrollment (if_owner read): Can(read, doc owner=self)=true, owner=other=false;
	// ListWhere returns sql "owner = $1" with arg the student.
}
func TestPermlevelFieldStripping(t *testing.T) {
	// LMS Question: Course Creator has level 1 read → explanation_1 kept; LMS Student has no level 1 → dropped.
}
func TestHookMustAlsoAgree(t *testing.T) {
	// register HasPermission("LMS Category", deny all) → Moderator Can(read)=false despite docperm.
}
func TestAdministratorBypass(t *testing.T) { /* actor.System can delete LMS Payment */ }
func TestGuestHasNoReadOnLMSEnrollment(t *testing.T) { /* ListWhere → PermissionError */ }
```

`pairs_test.go` is run after Task 14 registers the P1 hooks, and extended by later phases. It asserts that every doctype in `HookedDoctypes().has` minus `{File, LMS Quiz, LMS Programming Exercise, LMS Assignment, LMS Question}` is in `query`, and vice versa. That is the exemption list from `lms/tests/test_permission_pairs.py`.

- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): Frappe-equivalent permission engine with docperm snapshot`

---

### Task 9: Lifecycle hooks + perm-checked model service

**Files:**
- Create: `internal/hooks/hooks.go`, `internal/model/model.go`
- Test: `internal/hooks/hooks_test.go`, `internal/model/model_test.go`

**Interfaces:**
- Produces:
  - `type hooks.Event string`, with consts `BeforeInsert, Validate, AfterInsert, BeforeSave, OnUpdate, OnTrash, AfterDelete`
  - `type hooks.Ctx struct{ Ctx context.Context; Tx pgx.Tx; Actor actor.Actor; Doc document.Doc; Old document.Doc /* nil on insert */ }`
  - `type hooks.Fn func(*hooks.Ctx) error`; `hooks.New() *Bus`; `(*Bus) On(doctype string, ev Event, fn Fn)` (`doctype "*"` = all); `(*Bus) Fire(ev Event, doctype string, hc *Ctx) error` (specific handlers first, then `*`; the first error aborts)
  - `model.New(pool *pgxpool.Pool, st *store.Store, pe *perm.Engine, bus *hooks.Bus, r *schema.Registry) *Model`
  - `(*Model) Get(ctx, doctype, name string) (document.Doc, error)` checks `Read` (miss → `compat.Permission("No permission for %s", doctype)`, but a non-existent doc → NotFound only after the doctype-level read check) and strips fields with `FilterFields`.
  - `(*Model) List(ctx, lq store.ListQuery) ([]document.Doc, error)` and `Count`, AND `ListWhere`. When `lq.Parent != ""`, it checks read on the parent doctype and lists the children.
  - `(*Model) Insert(ctx, d document.Doc) (document.Doc, error)`: one transaction. `Create` check, `CheckWritableFields`, then `BeforeInsert`, `Validate`, `BeforeSave`, store insert, `AfterInsert`, `OnUpdate`, commit. A child doctype with `parent`/`parenttype`/`parentfield` set requires `Write` on the parent doc and appends a row to it.
  - `(*Model) Update(ctx, doctype, name string, values document.Doc) (document.Doc, error)`: transaction with row lock `SELECT … FOR UPDATE`, `Write` check against the stored doc **and** the merged doc, `CheckWritableFields`, then `Validate`, `BeforeSave`, store update, `OnUpdate`.
  - `(*Model) Delete(ctx, doctype, name string) error`: `Delete` check, then `OnTrash`, store delete, `AfterDelete`.
  - `(*Model) Rename(ctx, doctype, old, new string) error`: `Write` check plus doctype `allow_rename`.
  - `(*Model) Tx(ctx, fn func(ctx context.Context, tx pgx.Tx) error) error` lets domain code compose writes. Model methods detect an existing tx in ctx via `model.WithTx(ctx, tx)`.
  - Actor comes from `actor.From(ctx)`.

- [ ] **Step 1: Write failing tests:**
  - A student cannot insert `LMS Course` (PermissionError); a Moderator can.
  - A `Validate` hook error aborts the insert, and nothing is persisted.
  - `OnUpdate` sees `Old`.
  - A student's `List` on `LMS Enrollment` returns only their own rows.
  - A student inserting a `Has Role` child row with `parent` = another user → PermissionError (no write on that User).
  - The self-edit case for roles is covered by the `User` `Validate` hook in Task 14 (`TestUserRolesNotSelfEditable`).
- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): lifecycle hooks and permission-checked model service`

---

### Task 10: Method registry, dispatcher, inventory

**Files:**
- Create: `internal/compat/registry.go`; copy `docs/superpowers/plans/2026-10-02-go-backend-inventory.tsv` → `internal/compat/inventory.tsv`
- Test: `internal/compat/registry_test.go`

**Interfaces:**
- Produces:
  - `type Handler func(c *echo.Context, a Args) (any, error)`
  - `type Method struct{ Name string; Handler Handler; AllowGuest bool; Methods []string /* default GET,POST */; Raw bool /* handler writes the response itself */ }`
  - `compat.NewRegistry() *Registry`; `(*Registry) Register(m Method)` (panics on duplicate); `(*Registry) Names() []string`; `(*Registry) Guest() []string` (sorted)
  - `(*Registry) Handler(dev bool) echo.HandlerFunc` mounted at `/api/method/:name`. Flow: lookup (unknown name → if inventoried: `NotImplemented("%s is planned for %s", name, phase)`, else `NotFound("Method %s not found", name)`), HTTP method check, guest check (`actor.From(ctx).IsGuest() && !AllowGuest` → `Authentication("Not permitted")`), `ParseArgs`, handler, then `WriteMessage` unless `Raw`.
  - `compat.Inventory() []InventoryRow` with `InventoryRow{Phase, Access, Caller, Method string}` from the embedded TSV.

- [ ] **Step 1: Write failing tests:** a registered method returns `{"message": …}`; a guest calling an auth method → 401 `AuthenticationError`; `lms.lms.api.get_courses`-style inventoried-but-unregistered → 501 with message containing `P2`; an unknown name → 404; `TestEveryRegisteredMethodIsInventoried` (after Task 14, iterate app registry names ⊆ inventory); `TestGuestSurfaceMatchesInventory` (registry `Guest()` ⊆ inventory rows with access `guest`, the port of `test_guest_surface.py`).
- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): whitelisted method registry and dispatcher`

---

### Task 11: Auth — passwords, sessions, login/logout, CSRF middleware

**Files:**
- Create: `internal/auth/password.go`, `session.go`, `login.go`, `middleware.go`
- Test: `internal/auth/auth_test.go`

**Interfaces:**
- Consumes: `model`, `store`, `compat`, `actor`
- Produces:
  - Table `user_password(user_name text primary key, hash text not null)` (goose migration `00002_user_password.sql`)
  - `auth.SetPassword(ctx, q store.DB, user, plain string) error` (argon2id `DefaultParams`), `auth.CheckPassword(ctx, q, user, plain string) (bool, error)`
  - `auth.New(pool, st *store.Store, cfg config.Config) *Auth`
  - `(*Auth) Middleware() echo.MiddlewareFunc`. It reads the `sid` cookie, loads a non-expired session, bumps `last_seen` and `expires_at = now()+7 days` at most once a minute, loads the user's roles (`has_role` rows + `All`), and puts `actor` + session into ctx. A disabled user is treated as Guest. For a non-GET with a session, the `X-Frappe-CSRF-Token` header must equal `csrf_token`, else `compat.CSRF("Invalid Request")`. Exempt paths: `/api/method/login`, `/api/method/logout`, `/socket.io/`. A stale/unknown `sid` → Guest + clear cookies.
  - `(*Auth) CSRFToken(ctx) string` (empty for Guest)
  - `(*Auth) SessionFromCookieHeader(ctx context.Context, header string) (actor.Actor, bool)` resolves an actor from a raw `Cookie` header, for the socket handshake.
  - Methods registered by `(*Auth) Register(r *compat.Registry)`:
    - `login` (guest, POST): args `usr` (email or username), `pwd`. Wrong credentials → `Authentication("Invalid login credentials")`. Success creates a session (`sid` = 56 hex chars, `csrf_token` = 32 hex chars), sets `last_login`, sets the cookies `sid` (HttpOnly, SameSite=Lax, Path=/, Secure per config, Max-Age 7d), `user_id`, `full_name`, `system_user` (`"yes"` if the user has any of System Manager/Moderator/Course Creator/Batch Evaluator else `"no"`), and `user_image` (non-HttpOnly), and writes the raw body `{"message":"Logged In","home_page":"/<LMSPath>","full_name":…}` (`Raw: true`).
    - `logout` (auth, GET/POST): deletes the session, sets `user_id=Guest` and expires the others, returns nil.
    - `frappe.sessions.clear` (auth, POST): deletes all the user's sessions except the current one, returns nil.
  - Login throttling: 5 failed attempts per `usr` per 10 minutes → `compat.Error{ExcType:"SecurityException", Status:429}` (in-memory map with TTL; a P9 task moves it to Postgres).

- [ ] **Step 1: Write failing tests**

```go
func TestLoginSetsCookiesAndBody(t *testing.T) {
	// app with seeded user a@x.com / "secret123", roles LMS Student
	res := post(t, srv, "/api/method/login", url.Values{"usr": {"a@x.com"}, "pwd": {"secret123"}})
	require.Equal(t, 200, res.StatusCode)
	cookies := byName(res.Cookies())
	require.True(t, cookies["sid"].HttpOnly); require.Equal(t, "a@x.com", cookies["user_id"].Value)
	require.Equal(t, "no", cookies["system_user"].Value)
	var body map[string]any; decode(res, &body); require.Equal(t, "Logged In", body["message"]); require.Equal(t, "/lms", body["home_page"])
}
func TestLoginWrongPassword401(t *testing.T) {}
func TestLoginByUsername(t *testing.T) {}
func TestStaleSidBecomesGuest(t *testing.T) { /* cookie sid=deadbeef → GET /api/method/lms.lms.api.get_user_info → 401 AuthenticationError and Set-Cookie user_id=Guest */ }
func TestCSRFRequiredOnPost(t *testing.T) { /* logged-in POST without header → 400 CSRFTokenError; with header → ok */ }
func TestCSRFTokenStableAcrossRequests(t *testing.T) { /* two boot renders in same session embed the same csrf_token; sessions row count = 1 */ }
func TestLogoutClearsSession(t *testing.T) {}
func TestDisabledUserIsGuest(t *testing.T) {}
func TestLoginThrottle(t *testing.T) { /* 6th wrong attempt → 429 */ }
```
(Test helpers `post`, `byName`, `decode`, and `newTestApp(t) (*app.App, *httptest.Server)` live in `internal/testutil/http.go`. `newTestApp` is completed in Task 15; until then these tests build the Echo instance directly from `auth` + `compat`.)

- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): password auth, Postgres sessions and CSRF`

---

### Task 12: `frappe.client.*` and `search_link`

**Files:**
- Create: `internal/client/client.go`
- Test: `internal/client/client_test.go`

**Interfaces:**
- Consumes: `model.Model`, `store.Parse*`, `compat.Registry`
- Produces: `client.Register(r *compat.Registry, m *model.Model, reg *schema.Registry)` registering (all auth-only, matching Frappe signatures):
  - `frappe.client.get(doctype, name?, filters?)` → full doc (children included, perm-filtered). With only `filters`, it resolves the first matching name.
  - `frappe.client.get_list(doctype, fields?, filters?, or_filters?, order_by?, limit_start?, limit_page_length? (default 20; 0 = all), limit?, start?, parent?)` → `[]Doc`
  - `frappe.client.get_count(doctype, filters?)` → int
  - `frappe.client.get_value(doctype, fieldname (string | list | JSON list), filters (name string | dict | JSON), as_dict? (default true), parent?)`. With a single fieldname string it returns `{fieldname: value}`, with a list `{f1: v1, …}`, and `null` when no row.
  - `frappe.client.get_single_value(doctype, field)` → scalar
  - `frappe.client.insert(doc)` → inserted doc
  - `frappe.client.set_value(doctype, name, fieldname (string | dict), value?)`. String + value → `{fieldname: value}`. It returns the updated doc.
  - `frappe.client.delete(doctype, name)` → nil
  - `frappe.client.rename_doc(doctype, old_name, new_name, merge? must be falsy)` → new name
  - `frappe.desk.search.search_link(doctype, txt, filters?, page_length? default 10, reference_doctype?, ignore_user_permissions?)` → `[{value, label, description}]`. It matches `name ILIKE %txt%` OR title_field OR each `search_fields` entry, ANDed with filters and `ListWhere`, ordered by exact-prefix first then `modified desc`. `label` = title_field value when `show_title_field_in_link`, else `""`. `description` = the search_fields values joined with `", "`.

- [ ] **Step 1: Write failing tests:** `get_value` with string fieldname and string filters returns `{"title": "Go 101"}`; with a list fieldname; `get_value` on a missing row → `null`; `get_list` with `limit_page_length: 0` returns all; `set_value` with dict fieldname; a student `set_value` on someone else's `LMS Enrollment` → 403; `insert` of a `Lesson Reference` child with parent fields appends to the chapter (requires write on chapter → as Moderator OK, as student 403); `search_link` on `LMS Course` with `txt:"go"` returns label=title; `search_link` respects `filters` sent as a JSON string; `get_list` on `Notification Log` as student returns only `for_user = self` (depends on the Task 14 hook; place this test in `shell_test.go`).
- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): frappe.client CRUD and link search`

---

### Task 13: Files — upload and serving

**Files:**
- Create: `internal/files/files.go`
- Test: `internal/files/files_test.go`

**Interfaces:**
- Produces: `files.New(cfg config.Config, m *model.Model) *Files`; `(*Files) Register(r *compat.Registry)`; `(*Files) Mount(e *echo.Echo)`.
  - `upload_file` (auth, POST, multipart, body limit 25 MB → `compat.Error{ExcType:"ValidationError",Status:413}` "File too large"): fields `file`, `is_private` (`"1"`/`"0"`), `folder`, `doctype`, `docname`, `fieldname`, `file_url` (link an existing URL with no bytes). The file name is reduced to its base name, characters outside `[\p{L}\p{N}._ -]` become `_`, and on collision `-<5 hex>` is appended before the extension. It is stored at `<FilesDir>/public/files/<name>` or `<FilesDir>/private/files/<name>`. It inserts a `File` doc with `file_url` `/files/<name>` or `/private/files/<name>` and `content_hash` sha256, then returns the File doc (`{name, file_name, file_url, is_private, file_size, …}`). If `doctype`/`docname` are given, the actor must have `Write` on that doc, else 403.
  - `GET /files/*` streams from the public dir (`Cache-Control: public, max-age=31536000`).
  - `GET /private/files/*` requires a `File` row with that `file_url` that the actor can `Read` (owner, attached doc readable via `perm.Can`, or a registered `File` HasPermission hook added in later phases), else 403. Path containment: the resolved path must stay inside the private dir.

- [ ] **Step 1: Write failing tests:** `TestUploadPublic` (bytes round-trip via `/files/x.txt`); `TestUploadRejectsTraversal` (name `../../etc/passwd` stored as `passwd` inside FilesDir, nothing outside); `TestUploadTooLarge` (26 MB → 413); `TestPrivateFileOwnerOnly` (owner 200, other student 403, guest 403); `TestUploadAttachRequiresWrite`.
- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Commit** `feat(backend): file upload and permission-checked serving`

---

### Task 14: Realtime, jobs, i18n, platform, shell domain + seed

**Files:**
- Create: `internal/realtime/realtime.go`, `internal/jobs/jobs.go`, `internal/i18n/i18n.go`, `internal/platform/platform.go`, `internal/domain/shell/shell.go`, `seed.go`
- Copy: `lms/locale/*.po` → `internal/i18n/locale/`; `lms/fixtures/{function,industry,lms_category}.json` → `internal/domain/shell/fixtures/`
- Test: `realtime_test.go`, `jobs_test.go`, `i18n_test.go`, `domain/shell/shell_test.go`

**Interfaces:**
- Produces:
  - `realtime.New(siteName string, a *auth.Auth, pe *perm.Engine) *Hub`; `(*Hub) Handler() http.Handler` mounted at `/socket.io/` (server path `/socket.io`, namespace `/<siteName>`). On connect it authenticates from the handshake `Cookie` header via `a.SessionFromCookieHeader`, joins the room `user:<name>` (guests join only `all`), and handles the event `doctype_subscribe` (arg doctype) by joining `doctype:<dt>` when `pe.Can(ctx, actor, dt, perm.Read, nil)`.
  - `(*Hub) PublishUser(user, event string, payload any)`, `(*Hub) PublishDoctype(doctype, event string, payload any)`, `(*Hub) PublishAll(event string, payload any)`
  - `jobs.New(pool *pgxpool.Pool) (*Jobs, error)`. It wraps `river.Client[pgx.Tx]` with queue `default` (MaxWorkers 10). `jobs.Register[T river.JobArgs](j *Jobs, w river.Worker[T])`, `(*Jobs) Periodic(interval time.Duration, args river.JobArgs)`, `(*Jobs) InsertTx(ctx, tx pgx.Tx, args river.JobArgs) error`, `(*Jobs) Start(ctx) error`, `(*Jobs) Stop(ctx) error`. Domain packages register workers and periodic jobs before `Start`.
  - `i18n.Load() (*Catalog, error)` (all `.po` files, embedded), `(*Catalog) All(lang string) map[string]string` (msgid → msgstr, empty msgstr skipped; `""` or `"en"` → empty map), `(*Catalog) T(lang, msg string) string`
  - `platform.P struct{ Cfg config.Config; Pool *pgxpool.Pool; Schema *schema.Registry; Store *store.Store; Perm *perm.Engine; Hooks *hooks.Bus; Model *model.Model; Methods *compat.Registry; Auth *auth.Auth; Hub *realtime.Hub; Jobs *jobs.Jobs; I18n *i18n.Catalog }`
  - `shell.Register(p *platform.P)` registers the P1 methods below, plus hooks:
    - `Notification Log`: HasPermission/QueryCondition = `for_user = actor` (Admin/System Manager unrestricted). `AfterInsert`/`OnUpdate` → `Hub.PublishUser(for_user, "publish_lms_notifications", nil)`.
    - `User`: `Validate` refuses changes to `roles` unless the actor has System Manager or Moderator, and refuses removing `LMS Student`. `BeforeInsert` adds `LMS Student` to `roles` when absent and sets `full_name` = first + last when empty.
  - `shell.Seed(ctx, p *platform.P, adminPassword string) error` (idempotent): roles (the 8 in Global Constraints, `desk_access=0` for LMS roles); user `Administrator` (email `admin@example.com`, roles System Manager, Moderator, Course Creator, Batch Evaluator) with the given password; LMS Category/Function/Industry fixtures; `LMS Source` rows (the 6 from `lms/install.py:create_batch_source`); LMS Settings `sidebar_items` seeded with the 13 built-in rows from `lms/hooks.py:standard_sidebar_items` in that order, `hidden` derived from the legacy Check fields (port `lms/lms/sidebar.py:seed_sidebar_items`); Website Settings `app_name="Frappe Learning"`.

P1 shell methods (copy return shapes from the Python sources named):

| Method | Access | Python source | Notes |
|---|---|---|---|
| `lms.lms.api.get_user_info` | auth | `api.py:69` | Guest → `null`. `is_fc_site=false`, `sitename=cfg.SiteName`, `developer_mode=cfg.Dev?1:0`, `permissions` = `_doctype_permissions` over the 8 `PERMISSION_DOCTYPES` |
| `lms.lms.api.get_branding` | guest | `api.py:465` | image fields as `{file_name,file_size,file_url}` via File lookup, `null` if unset |
| `lms.lms.api.get_translations` | guest | `api.py:165` | user `language`, else System Settings `language` |
| `lms.lms.api.get_lms_settings` | guest | `api.py:2058` | 13 allowed fields + `is_payments_app_installed: false` |
| `lms.lms.api.get_sidebar_settings` | guest | `api.py:861`, `sidebar.py:244` | guest + `allow_guest_access=0` → `[]` |
| `lms.lms.api.get_doc_permissions_many` | auth | `api.py:109` | ≤200 names, unreadable → `{}` |
| `lms.lms.api.get_notifications` | auth | `api.py:2025` | 50 newest, `from_user_details` |
| `lms.lms.api.get_all_users` | auth | `api.py:846` | Moderator/Course Creator/Batch Evaluator only |
| `lms.lms.api.get_pwa_manifest` | guest, Raw | `api.py:2658` | `application/manifest+json` |
| `lms.lms.onboarding.get_first_course` / `get_first_batch` | auth | `onboarding.py` | |
| `frappe.desk.doctype.notification_log.notification_log.mark_as_read` | auth | Frappe | arg `docname`; sets `read=1` if `for_user` = actor |
| `…notification_log.mark_all_as_read` | auth | Frappe | all of the actor's unread |
| `frappe.geo.country_info.get_country_timezone_info` | auth | Frappe | `{"country_info": {}, "all_timezones": [sorted IANA names]}` built from Go's embedded tzdata (`time/tzdata` import) |
| `frappe.onboarding.get_onboarding_status` | auth | Frappe | `json.loads(User.onboarding_status or "{}")` |
| `frappe.onboarding.update_user_onboarding_status` | auth | Frappe | args `steps` (JSON string), `appName`; stores under that key |
| `frappe.utils.telemetry.pulse.client.boot_config` | guest | Frappe | `{"enabled": false}` |
| `frappe.apps.get_apps` | auth | Frappe | `[]` |

- [ ] **Step 1: Write failing tests**

```go
func TestRealtimeUserRoom(t *testing.T) {
	// start test app; log in as a@x.com; connect socket.io client to srv.URL + "/" + siteName with Cookie header;
	// hub.PublishUser("a@x.com","publish_lms_notifications",nil) → client receives event within 2s;
	// second client logged in as b@x.com does not receive it.
}
func TestJobRunsAndPeriodic(t *testing.T) { /* register worker that writes to a chan; InsertTx then commit → received within 5s */ }
func TestI18nIndonesian(t *testing.T) { c, _ := i18n.Load(); require.Equal(t, "Tentang", c.All("id")["About"]) }
func TestGetUserInfoShape(t *testing.T) {
	// as Administrator: keys name,email,enabled,user_image,full_name,user_type,username,bio,headline,roles,
	// is_instructor,is_moderator,is_evaluator,is_student,is_fc_site,is_system_manager,sitename,developer_mode,permissions;
	// permissions["LMS Course"]["create"] == 1
}
func TestGetUserInfoGuestNull(t *testing.T) {}
func TestSidebarSettingsSeeded(t *testing.T) { /* 13 sidebar_rows in hook order, legacy keys courses..programming_exercises = 1 */ }
func TestSidebarGuestBlockedWhenGuestAccessOff(t *testing.T) {}
func TestNotificationsScopedAndRealtime(t *testing.T) { /* student sees only own via get_list + get_notifications; insert fires publish_lms_notifications */ }
func TestMarkAsReadOthersIgnored(t *testing.T) {}
func TestUserRolesNotSelfEditable(t *testing.T) { /* student set_value User self roles → PermissionError */ }
func TestDocPermissionsManyHidesUnreadable(t *testing.T) {}
func TestTimezones(t *testing.T) { /* all_timezones contains "Asia/Jakarta", sorted */ }
func TestSeedIdempotent(t *testing.T) { /* Seed twice; 1 Administrator; 7 categories */ }
```

- [ ] **Step 2–5:** FAIL → implement → PASS. Run `pairs_test.go` now (Notification Log has both hooks).
- [ ] **Step 6: Commit** `feat(backend): realtime, jobs, i18n and SPA shell methods`

---

### Task 15: Web — SPA host with boot data, login page, redirects, app wiring, CLI

**Files:**
- Create: `internal/web/boot.go`, `spa.go`, `login_page.go`, `login.html`, `redirects.go`, `web/embed.go`, `web/dist/.gitkeep`, `internal/app/app.go`, `cmd/lms/main.go`, `internal/testutil/http.go`
- Test: `internal/web/boot_test.go`, `internal/app/app_test.go`

**Interfaces:**
- Produces:
  - `web.Dist` (`embed.FS`, `all:dist`). With `LMS_DEV=1` it is served from `os.DirFS("web/dist")`.
  - `web.Boot(ctx, p *platform.P) map[string]any` with keys exactly as `lms/www/_lms.py:get_boot`: `frappe_version` (`"lms-go"`), `read_only_mode` (false), `csrf_token`, `site_name`, `lms_path`, `lang`, `text_direction` (`ltr`/`rtl`: LMS Settings `text_direction` "Left to Right"/"Right to Left", else `rtl` for `ar`, `fa`, `he`, `ur`), `date_format`
  - `web.Mount(e *echo.Echo, p *platform.P)`:
    - `GET /<LMSPath>` and `GET /<LMSPath>/*` render `lms.html` with pongo2 (context `boot`, `title` = Website Settings app_name or "Frappe Learning", `favicon` = Website Settings favicon or `/assets/lms/frontend/favicon.png`, `meta` = `{title, description: LMS Settings meta_description, image: meta_image or favicon, keywords: meta_keywords, link: "/<LMSPath>"}`), with a `tojson` filter registered. `Cache-Control: no-store`.
    - `GET /assets/lms/frontend/*` serves the embedded dist (immutable cache for hashed files). `GET /assets/lms/images/*` serves files copied from `lms/public/images` into `web/static/images` (embedded).
    - `GET /login` serves an embedded `login.html` (plain HTML + inline JS POSTing `usr`/`pwd` to `/api/method/login`, then redirecting to `?redirect-to` or the returned `home_page`; already logged in → redirect to `/<LMSPath>`). Styling follows the frappe-ui look: system font, 1px borders, no gradients.
    - `GET /` → 302 `/<LMSPath>`; `/app`, `/app/*`, `/desk`, `/desk/*` → 302 `/<LMSPath>`
  - `app.New(ctx, cfg config.Config) (*App, error)` builds `platform.P` in this order: pool → `db.Migrate` → `schema.Load` → `schema.Sync` → store/perm/hooks/model → registry → auth (Register) → client (Register) → files → i18n → hub → jobs → `shell.Register` → Echo (middleware order: Recover, RequestLogger, BodyLimit 30 MB, auth.Middleware; routes: `/api/method/:name` registry handler, files, socket.io, web). `(*App) Echo() *echo.Echo`, `(*App) Platform() *platform.P`, `(*App) Run(ctx) error` (start jobs, serve on `cfg.Addr`, graceful shutdown on ctx done), `(*App) Close()`.
  - `cmd/lms` subcommands: `serve`; `migrate` (pool + migrate + sync + seed using `LMS_ADMIN_PASSWORD`, which is required on the first seed); `user add --email E --name N --password P --roles "Moderator,Course Creator"`; `user passwd --email E --password P`.
  - `testutil.NewApp(t) (*app.App, *httptest.Server)` builds the app on `testutil.NewDB`, seeds with admin password `admin`, and creates `student@example.com` / `student` with role LMS Student. Plus helpers `Login(t, srv, usr, pwd) *http.Client` (cookie jar + CSRF captured from the boot page: GET `/lms`, regex `window\["csrf_token"\] = "([0-9a-f]+)"`), `CallMethod(t, client, srv, name string, args map[string]any) (int, map[string]any)`.

- [ ] **Step 1: Write failing tests**

```go
func TestBootPageRendersBootData(t *testing.T) {
	_, srv := testutil.NewApp(t)
	// web/dist/lms.html fixture with the frappe-ui boot block and {{ boot.lang }}
	res, _ := http.Get(srv.URL + "/lms/courses")
	body := readAll(res); require.Equal(t, 200, res.StatusCode)
	require.Contains(t, body, `window["site_name"] = "lms.localhost";`)
	require.Contains(t, body, `window["lms_path"] = "lms";`)
	require.Contains(t, body, `<html lang="en" dir="ltr">`)
	require.Contains(t, body, `window["csrf_token"] = "";`) // guest
}
func TestLoggedInBootHasCSRF(t *testing.T) {}
func TestRootAndDeskRedirect(t *testing.T) { /* "/", "/app/lms-course", "/desk/learning" → 302 Location /lms */ }
func TestLoginPageServed(t *testing.T) {}
func TestEndToEndLoginThenUserInfo(t *testing.T) {
	_, srv := testutil.NewApp(t); c := testutil.Login(t, srv, "student@example.com", "student")
	code, body := testutil.CallMethod(t, c, srv, "lms.lms.api.get_user_info", nil)
	require.Equal(t, 200, code); require.Equal(t, "student@example.com", body["message"].(map[string]any)["name"])
}
func TestUnportedMethod501(t *testing.T) { /* lms.lms.utils.get_courses → 501, message contains "P2" */ }
func TestEveryRegisteredMethodIsInventoried(t *testing.T) {}
func TestGuestSurfaceMatchesInventory(t *testing.T) {}
```
`TestBootPageRendersBootData` uses `testdata/lms.html` (a minimal copy of the frontend `index.html` plus the boot block) when `web/dist/lms.html` is absent. `app.New` accepts `cfg.DistFS fs.FS` (add the field to Config, zero means embedded) so tests inject it.

- [ ] **Step 2–5:** FAIL → implement → PASS.
- [ ] **Step 6: Manual smoke:** `make db && LMS_DATABASE_URL=postgres://lms:lms@localhost:5433/lms?sslmode=disable LMS_ADMIN_PASSWORD=admin go run ./cmd/lms migrate && go run ./cmd/lms serve`. Then `curl -s localhost:8000/api/method/lms.lms.api.get_branding` → `{"message":{"app_name":"Frappe Learning",…}}`.
- [ ] **Step 7: Commit** `feat(backend): SPA host, login page, app wiring and CLI`

---

### Task 16: Frontend decoupling (pnpm, vendored @framework/ui, socket, build output)

**Files:**
- Modify: `frontend/src/socket.js`, `frontend/vite.config.js`, `frontend/package.json`, root `package.json`
- Create: `frontend/vendor/framework-ui/` (vendored), `frontend/pnpm-lock.yaml`
- Delete: `frontend/yarn.lock`, `yarn.lock` (root), `frontend/yarn-error.log`, `yarn-error.log`
- Test: `frontend/src/tests/socket.test.ts` (new)

**Interfaces:**
- Consumes: Go server routes from Task 15 (`/assets/lms/frontend/`, `/socket.io/`, `window.site_name`)
- Produces: `pnpm build` writes `web/dist/` including `lms.html` (with the Jinja boot block intact)

- [ ] **Step 1: Vendor.** `git clone --depth 1 --filter=blob:none --sparse https://github.com/frappe/frappe.git /tmp/frappe-ui-src && cd /tmp/frappe-ui-src && git checkout b87abaf90928515374710690ca146f23af4a624e && git sparse-checkout set ui`, then `cp -r ui <repo>/frontend/vendor/framework-ui && cp LICENSE <repo>/frontend/vendor/framework-ui/LICENSE`. Remove `vendor/framework-ui/{yarn.lock,node_modules}`. Add `frontend/vendor/framework-ui/VENDORED.md` stating the source repo, commit, and date `2026-10-02`.
- [ ] **Step 2: Write failing test** `socket.test.ts`:

```ts
import { describe, it, expect, vi } from 'vitest'
const io = vi.fn(() => ({}))
vi.mock('socket.io-client', () => ({ io }))
describe('initSocket', () => {
	it('connects to the page origin on the site namespace', async () => {
		;(window as any).site_name = 'lms.localhost'
		const { initSocket } = await import('@/socket')
		initSocket()
		expect(io).toHaveBeenCalledWith(`${window.location.origin}/lms.localhost`, { withCredentials: true, reconnectionAttempts: 5 })
	})
})
```
- [ ] **Step 3: Run** `cd frontend && pnpm install && pnpm vitest run src/tests/socket.test.ts`. Expected: FAIL (the import of `common_site_config.json` fails to resolve).
- [ ] **Step 4: Implement.**
  - `socket.js`:
    ```js
    import { io } from 'socket.io-client'
    export function initSocket() {
    	const siteName = window.site_name || window.location.hostname
    	return io(`${window.location.origin}/${siteName}`, { withCredentials: true, reconnectionAttempts: 5 })
    }
    ```
  - `package.json`: `"@framework/ui": "link:./vendor/framework-ui"`, `"build": "vite build --base=/assets/lms/frontend/"`, remove `copy-html-entry`. Add `"packageManager": "pnpm@<installed version>"`.
  - `vite.config.js`: delete `assertFrameworkUiLinked` and its call. Set `buildConfig: { outDir: path.resolve(__dirname, '../web/dist'), indexHtmlPath: path.resolve(__dirname, '../web/dist/lms.html'), baseUrl: '/assets/lms/frontend/' }`. Set `frappeProxy: { source: '^/(app|login|api|assets|files|private|socket.io)' }`. Change the PWA workbox `globDirectory` to `path.resolve(__dirname, '../web/dist')`.
  - Root `package.json` scripts: `"postinstall": "cd frontend && pnpm install"`, `"dev": "cd frontend && pnpm dev"`, `"build": "cd frontend && pnpm build"`.
  - `rm frontend/yarn.lock yarn.lock frontend/yarn-error.log yarn-error.log`, then `cd frontend && pnpm install` (creates `pnpm-lock.yaml`).
- [ ] **Step 5: Run** `cd frontend && pnpm vitest run`. Expected: full suite PASS. If an existing test asserted the old socket URL, update only its expectation and list it in the commit message.
- [ ] **Step 6: Build** `pnpm build`. Expected: `web/dist/lms.html` exists and contains `{% for key in boot %}`. Then `make build && ls -la bin/lms`.
- [ ] **Step 7: Commit** `build(frontend): pnpm, vendored @framework/ui, Go-served socket and build output`

---

### Task 17: Shell e2e + CI

**Files:**
- Create: `e2e/shell.spec.ts`, `.github/workflows/backend.yml`
- Modify: `e2e/config.ts` (default `baseURL` → `http://localhost:8000`), `e2e/global.setup.ts` (default user `admin@example.com`)
- Modify: `.github/workflows/ci.yml`, `ui-tests.yml`, `build-and-commit-assets.yml`, `build.yml` (add `if: false` with comment `# Frappe pipeline retired by Go backend; removed in P9`)

**Interfaces:**
- Consumes: `bin/lms`, `make run`

- [ ] **Step 1: Write the e2e spec**

```ts
import { test, expect } from './fixtures'
test.describe('App shell on Go backend', () => {
	test('loads with sidebar and user menu', async ({ page }) => {
		await page.goto('/lms')
		await expect(page.getByRole('link', { name: 'Courses' }).first()).toBeVisible()
		await expect(page.getByText('Administrator').first()).toBeVisible()
	})
	test('notifications panel opens', async ({ page }) => {
		await page.goto('/lms')
		await page.getByRole('button', { name: /notifications/i }).first().click()
		await expect(page.getByText(/notifications/i).first()).toBeVisible()
	})
	test('logout returns to login', async ({ page }) => {
		await page.goto('/lms')
		await page.getByText('Administrator').first().click()
		await page.getByRole('menuitem', { name: /log out/i }).click()
		await expect(page).toHaveURL(/\/login|\/lms\/courses/)
	})
})
test('guest is redirected to login when guest access is off', async ({ browser }) => {
	// new context without storageState; set allow_guest_access=0 via admin API first; goto /lms → /login
})
```
- [ ] **Step 2: Run** `make db && make run` in one terminal, then `pnpm exec playwright test e2e/shell.spec.ts` in another. Expected: PASS. Fix backend gaps found here by adding tests in the owning package (not by editing the frontend).
- [ ] **Step 3: CI** `backend.yml`: on push/PR. Service `pgvector/pgvector:pg17`. Steps: setup-go `1.27`, pnpm setup, node 24, `pnpm --dir frontend install --frozen-lockfile`, `pnpm --dir frontend vitest run`, `pnpm --dir frontend build`, `golangci-lint run && go test ./...` with `LMS_TEST_DATABASE_URL`, then build the binary, run `migrate` + `serve` in the background, and run `npx playwright install --with-deps chromium && npx playwright test e2e/shell.spec.ts`.
- [ ] **Step 4: Commit** `ci: Go backend pipeline with shell e2e; retire Frappe workflows`

---

## Definition of Done (P1)
- `make test` green. `golangci-lint` clean. `pnpm vitest run` green. `e2e/shell.spec.ts` green in CI.
- Every P1 row in `inventory.tsv` is registered. Every other row answers 501 naming its phase.
- `bin/lms` is the only process besides Postgres. No Python, Redis, or Node process at runtime.
- The `frontend/src` diff is limited to `socket.js` plus the new `tests/socket.test.ts`.
