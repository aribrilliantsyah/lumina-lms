# Area agent brief (lumina-go)

You are porting one area of the Frappe LMS backend (Python) to Go. The frontend (Vue SPA in `frontend/`) does not change. Your Go code must answer every request the SPA makes for your area with the **same JSON shape** the Python code returns.

## Repos
- Go repo (write here): `/home/ordinary/Documents/Repos/Go/lumina-go` — module `lms`, Go 1.27.
- Python reference (read only): `/home/ordinary/Documents/Repos/Python/lms`
  - `lms/lms/api.py`, `lms/lms/utils.py`, `lms/lms/permissions.py`, `lms/lms/user.py`, `lms/lms/payments.py`, `lms/lms/email_account.py`, `lms/lms/course_import_export.py`, `lms/command_palette.py`, `lms/hooks.py`
  - Doctype controllers: `lms/lms/doctype/<snake>/<snake>.py`, `lms/job/doctype/...`
  - Security tests to port: `lms/tests/security/*.py`, `lms/tests/*.py`, `lms/lms/test_*.py`
- Frontend callers: `grep -rn "<method name>" frontend/src` shows which keys the SPA reads.

## What already exists (do not rewrite; extend only if you must, see "Shared files")
- `internal/compat` — wire protocol. Errors: `compat.Validation(...)` (417), `compat.Permission(...)` (403), `compat.NotFound(...)` (404), `compat.Duplicate(...)` (409), `compat.Authentication(...)` (401), `compat.Mandatory`, `compat.LinkExists`. Method registry: `p.Methods.Add(name, handler)` (logged-in only), `p.Methods.AddGuest(name, handler)` (guest allowed — only if inventory says `guest`), `p.Methods.Register(compat.Method{..., Raw: true})` for handlers that write their own response. Handler signature `func(c *echo.Context, a compat.Args) (any, error)`; return value is wrapped as `{"message": value}`. Args: `a.String("x")`, `a.Int("x", def)`, `a.Bool("x")`, `a.JSON("x", &dst)` (accepts JSON string or object), `a.Raw("x")`, `a.Has("x")`.
- `internal/document.Doc` = `map[string]any` with `Str/Int/Float/Bool/Children/Name/Clone/Pick`.
- `internal/store` — generic metadata-driven SQL. `p.Store.Get/List/Count/Value/SingleValue/GetSingle/Exists/SetValue/Insert/Update/Delete`. `store.ListQuery{Doctype, Fields, Filters, OrderBy:"creation desc", Limit, Start, Where: squirrel.Sqlizer}`, `store.Eq(map)`, `store.Filter{Field, Op, Value}` (ops: = != > < >= <= like "not like" in "not in" is between). Table name of a doctype: `schema.TableName("LMS Course") == "lms_course"`; quote identifiers with `store.QI(name)`. Raw SQL via `p.Model.DB(ctx).Query/QueryRow/Exec` (pgx, `$1` placeholders) is fine for joins/aggregates — **never** interpolate user input into SQL.
- `internal/model` (`p.Model`) — permission-checked CRUD with lifecycle hooks, transactions (`p.Model.Tx(ctx, func(ctx, tx) error)`), `model.Sudo(ctx)` to bypass permission checks (equivalent of `ignore_permissions=True` / `frappe.get_all`). Use `p.Model.Insert/Update/Delete/Get/List` for writes so hooks run; `p.Store.*` with `p.Model.DB(ctx)` for raw reads that Python does with `frappe.get_all`/`frappe.db.get_value` (no permission check).
- `internal/hooks` — `p.Hooks.On("LMS Course", hooks.Validate, func(hc *hooks.Ctx) error {...})`. Events: BeforeInsert, Validate, BeforeSave, AfterInsert, OnUpdate, OnTrash, AfterDelete, AfterCommit. `hc.Doc` (mutable), `hc.Old` (nil on insert), `hc.IsNew`, `hc.Actor`, `hc.Tx`, `hc.Ctx`. Frappe `on_change` ≈ OnUpdate + AfterInsert. `fetch_from` fields and Select validation are already applied by the model.
- `internal/perm` (`p.Perm`) — JSON docperms. Port Python `has_permission` hooks with `p.Perm.RegisterHasPermission(doctype, func(ctx, a actor.Actor, doc document.Doc, pt perm.PType) bool)` and `permission_query_conditions` with `p.Perm.RegisterQueryCondition(doctype, func(ctx, a) (squirrel.Sqlizer, error))` (return nil = no restriction; reference columns as `"lms_course"."published"`). `p.Perm.Can(ctx, a, doctype, pt, doc)`, `p.Perm.CanDoctype(a, doctype, pt)`.
- `internal/actor` — `actor.From(ctx)` → `{User, Roles}`; `.IsGuest()`, `.IsAdmin()` (Administrator or System Manager), `.HasAnyRole(...)`.
- `internal/domain/common` — role helpers (`OnlyFor`, `IsModerator`, `AddRole`, `RemoveRole`, `UserFields`, `Setting`, `SettingBool`, `LMSRoute`, `IsCourseInstructor`, `IsEnrolled`).
- `internal/domain/access` — ports of `permissions.py`/`utils.py` access helpers: `CanModifyCourse`, `CanAuthorCourse`, `CanAccessCourse`, `CanModifyBatch`, `CanAuthorBatch`, `GetMembership`, `GuestAccessAllowed`, `ResolveLessonCourse`, `ResolveLessonAccess`, `CanAccessLesson`, `CoursesAuthoredBy`, `OrderedLessonRows`, `CompletedLessons`, `ComputeLockedLessons`, `LessonGate`, `LockedLessons`, `IsSiteAdmin`, `HasModeratorRole`, `ModeratorsAmong`.
- `internal/files` (`f`) — `f.Save(ctx, name, reader, private, attachDoc)`, `f.PathFor(url)`, `f.RegisterAccess(func(ctx, a, fileDoc) bool)` to grant private file reads, `f.CanRead`.
- `p.RT.PublishUser(user, event, data)`, `p.RT.PublishDoctype`, `p.RT.PublishDoc`, `p.RT.PublishAll` — Socket.IO (`frappe.publish_realtime`). Call inside `model.AfterCommit(ctx, fn)` when Python uses `after_commit=True`.
- `p.Mail.Send(ctx, platform.Mail{To, Subject, HTML})` — queued email (`frappe.sendmail`). Render templates with `html/template` or pongo2 (`github.com/flosch/pongo2/v6`); copy needed templates from `lms/templates/emails/` into your package and `//go:embed` them.
- `p.Jobs.Enqueue(name, fn)` — background (`frappe.enqueue`); `p.Periodic(name, "@hourly"|"@daily"|"@every 5m", fn)` — scheduler_events.
- `internal/domain.AddMeta`? No — SEO meta is optional; skip unless trivial.
- Doctype metadata JSON: `internal/schema/doctypes/lms/*.json` (copied from Python) and `internal/schema/doctypes/core/*.json` (hand-authored Frappe core doctypes: User, Has Role, Role, File, Notification Log, Website Settings, System Settings, Web Page). Tables are created automatically from these at startup.
- The User doctype already has lifecycle hooks in `internal/domain/shell/user.go` (name = email, full_name, username, default LMS Student role).

## Your package
Write only inside `internal/domain/<area>/` (already exists with an empty `Register`/`Mount`). You may add files and sub-packages there.

### Shared files (avoid; coordinate by keeping edits minimal and additive)
If your area needs a **new core doctype** (e.g. Comment, Event, Currency, Country, Address, Email Account, Email Queue, Discussion Topic, Discussion Reply, Print Format, Payment Gateway, Portal Settings), add a new JSON file `internal/schema/doctypes/core/<snake>.json` (format: see existing files there, e.g. `notification_log.json`; include `name`, `module: "Core"`, `fields`, `permissions` with System Manager full rights and whatever roles the LMS needs). Name the file after the doctype; never edit a core JSON another area might own. You may add a field to an existing core JSON only if strictly required — add, never remove/rename.

Do **not** edit: `internal/compat/*`, `internal/store/*`, `internal/model/*`, `internal/perm/*`, `internal/app/*`, `internal/apptest/*`, `internal/domain/all/*`, `internal/domain/shell/*`, `internal/domain/access/*`, `internal/domain/common/*`, `go.mod` (except `go get` of a genuinely needed library), `frontend/`. If you find a real bug in a shared package, write the smallest possible fix, mention it explicitly in your final report with the file and reason, and add a test.

## Method inventory
`internal/compat/inventory.tsv` columns: phase, access (guest|auth), caller (fe = SPA calls it, be = backend only), method. Implement every method assigned to you. Register a method under **exactly** the dotted name in the inventory. Use `AddGuest` only when access is `guest`. Unregistered inventory methods answer 501 automatically.

## Porting rules
1. Read the Python function and every helper it calls before writing Go. Match: argument names, return shape (keys, nesting, types: ints stay ints, bools that Python returns as 0/1 stay 0/1, `None` → `null`), error types, permission checks, and side effects.
2. Port the Python controller logic of the doctypes your area owns as hooks: `validate`, `before_insert`, `after_insert`, `on_update`, `on_trash`, autoname quirks, and their `has_permission`/`permission_query_conditions` from `hooks.py`.
3. Ports of Python security tests are required: for each Python security test in your scope, write a Go test that asserts the same allow/deny outcomes (name the test after the Python file). Plus at least one happy-path test per method family.
4. Frappe framework behaviours you may need to emulate: `frappe.get_all` = no permission check (use `p.Store.List` or `model.Sudo`); `frappe.get_list` = permission checked (`p.Model.List`); `frappe.only_for(roles)` = `common.OnlyFor`; `frappe.has_permission` = `p.Perm.Can`; `doc.insert(ignore_permissions=True)` = `p.Model.Insert(model.Sudo(ctx), doc)`; `frappe.db.set_value` = `p.Store.SetValue` (no hooks, no modified bump); `frappe.utils.now()` = `time.Now()`; dates in JSON come from the store already formatted.
5. Values read through `p.Store` come back typed: Check → int64 0/1, Int → int64, Float/Currency → float64, Date → `compat.Date`, Datetime → `compat.Datetime`, Text → string, missing → nil. When you build response maps yourself from raw SQL, format dates with `compat.FormatDatetime(t)` / `compat.FormatDate(t)`, and keep Check fields as 0/1 integers.
6. No TODO stubs that return fake data. If something truly cannot work without an external service (Zoom, Google, Razorpay/Stripe live API, Unsplash), implement the HTTP call properly with configuration read from the relevant settings doctype, and return a clear `compat.Validation` error when not configured.
7. Keep code idiomatic: small functions, no dead code, comments only where intent is not obvious.

## Testing
- Postgres runs on the host (user `postgres`, password `postgres`, app database `db_lumina_go`). Always run tests with:
  `cd /home/ordinary/Documents/Repos/Go/lumina-go && LMS_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable' go test ./internal/domain/<area>/...`
- HTTP-level tests use `internal/apptest`:
  ```go
  env := apptest.New(t, domain.Area{Name: "course", Register: course.Register, Mount: course.Mount})
  env.User(t, "s@x.com", "LMS Student")            // creates user w/ password + roles
  cl := env.Login(t, "s@x.com")                     // session + CSRF; env.Login(t, "Administrator") works too
  var out map[string]any
  cl.Call(t, "lms.lms.utils.get_courses", map[string]any{"filters": map[string]any{}}, &out) // requires 200
  cl.Fail(t, "frappe.client.insert", map[string]any{"doc": ...}, "PermissionError")          // requires non-200 + exc_type
  env.Insert(t, document.Doc{"doctype": "LMS Course", ...})   // sudo fixture insert as Administrator
  env.InsertAs(t, "i@x.com", document.Doc{...})              // sudo insert with owner = user
  env.Guest()                                                 // unauthenticated client
  cl.Upload(t, "a.pdf", bytes, map[string]string{"is_private":"1"})
  env.Mail.Sent                                               // captured emails
  ```
  If your area's tests need another area's behaviour (e.g. batch tests need course hooks), pass several areas to `apptest.New`. Pure helpers can use `testutil.NewSyncedDB(t)`.
- Before finishing: `go build ./... && go vet ./internal/domain/<area>/... && gofmt -l internal/domain/<area>` must be clean and your tests green. Also run `go test ./internal/domain/all/` (boots every area) to make sure registration does not panic (duplicate method names panic).

## Commits
Commit your work in the Go repo with `git add internal/domain/<area> internal/schema/doctypes/core/<your new files>` (only your files!) and a message like `feat(<area>): ...`. Several agents commit to the same repo concurrently: never `git add -A`, never `git stash`, never `git reset`, never `git checkout --` other paths, never rebase. If `git commit` fails because the index is locked, wait a few seconds and retry.

## Final report
Return: methods implemented (list), hooks/permission rules ported, Python tests ported, tests run + result (paste the `go test` summary line), any shared-file edits (file + reason), and anything not done with the reason.

## Work rhythm (mandatory)
A previous run of these tasks was interrupted after ~50 minutes of reading with nothing committed. Do not repeat that.
- Spend at most ~10 minutes reading before writing the first Go file. Read the Python for one method family, port it, test it, then move to the next.
- Commit after every method family that builds and passes its tests (`git add internal/domain/<area>/...` only). Small, frequent commits; an interrupted run must leave working, committed code behind.
- Work in this order: (1) permission hooks for your doctypes, (2) read methods the SPA calls on page load, (3) write methods, (4) background jobs / emails / external integrations, (5) remaining security test ports.
- Keep each `go test` run scoped to your package; the full `./internal/domain/all/` check only before your final commit.
