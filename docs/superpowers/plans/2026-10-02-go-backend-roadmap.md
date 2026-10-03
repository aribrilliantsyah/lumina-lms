# Go Backend Replacement — Roadmap

> Master index for all sub-projects. Only **P1** has an executable task plan now: [`2026-10-02-go-backend-p1-foundation.md`](./2026-10-02-go-backend-p1-foundation.md). Each later phase gets its own plan, written when the previous phase is merged, using the inventory and test lists below.

**Spec:** [`../specs/2026-10-02-go-backend-design.md`](../specs/2026-10-02-go-backend-design.md)
**Method inventory:** [`2026-10-02-go-backend-inventory.tsv`](./2026-10-02-go-backend-inventory.tsv). There are 173 methods, each tagged with a phase, guest/auth, and whether the frontend calls it. P1 copies it to `internal/compat/inventory.tsv`. An inventoried method that is not implemented yet answers `501 NotImplementedError` naming its phase.

## Phase overview

| Phase | Scope | Methods | Est. (1 dev) | Acceptance |
|---|---|---|---|---|
| **P1 Foundation** | Echo server, Postgres schema from DocType JSON, generic store, permission engine, auth/session/CSRF, `frappe.client.*`, search_link, uploads, Socket.IO, River jobs, SPA host + login page, shell methods, frontend decoupling | 32 | 3 wk | SPA shell loads, login/logout, sidebar, notifications; `e2e/shell.spec.ts` |
| **P2 Courses & content** | Course/chapter/lesson CRUD & ordering, outline, lesson body (Editor.js + markdown macros), enrollment (race-safe), progress, video watch, SCORM extract + serve, course import/export zip, reviews, categories, related courses, HTML sanitizer, route SEO meta | 28 | 4 wk | `e2e/course_creation.spec.ts` |
| **P3 Assessments** | Quiz/question bank, submit & scoring, proctoring violation logs + frames, assignments & submissions, programming exercises (`livecode_url` runner stays external), lesson-assessment sync, child-row move gate | 15 | 3 wk | `e2e/quiz.spec.ts` |
| **P4 Batches, programs, evaluation, certificates** | Batches, timetable, live class (Zoom/Meet), programs, evaluator slots & scheduling (hourly job), certificate requests/evaluations, certificate HTML/PDF (`download_pdf`), Google Calendar OAuth | 38 | 4 wk | `e2e/batch_creation.spec.ts` |
| **P5 Users, community, settings** | Signup, password reset, members/roles, profile, badges, streak/heatmap, discussions (+ realtime events), announcements, statistics/charts, command palette search (Postgres FTS), system prefs, sidebar editing, persona, demo data, DataImport CSV, `getdoctype` meta for FormLayout | 37 | 3 wk | profile/settings e2e (new specs) |
| **P6 Payments & integrations** | Payment gateways (Razorpay/Stripe direct), coupons, billing/order summary, email accounts + outbound mail queue, contact-us, `communication.email.make`, Unsplash, Raven stub | 18 | 3 wk | billing flow e2e (new) |
| **P7 Jobs board & notifications** | Job opportunities/applications, reports, notification triggers + daily reminder jobs | 5 | 1 wk | jobs e2e (new) |
| **P8 AI module** | Rewrite `docs/ai/*` for Go (pgvector replaces sqlite-vec, SSE or Socket.IO streaming), then implement per that spec | — | 4 wk | `docs/ai/EVALUATION.md` gates |
| **P9 Hardening & release** | Login throttling, audit log, rate limits, backups (`pg_dump` CLI), Docker image, CI (Go + Vitest + Playwright), delete `lms/` Python tree + Frappe CI, rewrite README/AGENTS.md | — | 2 wk | full e2e green in CI; `lms/` removed |

Total ≈ 27 weeks for one developer. Per-phase estimates get re-checked when each phase plan is written.

## Python security tests to port, by phase
Each becomes a Go test file of the same stem under the owning domain package.

- **P1:** `tests/test_docperm_snapshot.py`, `tests/test_guest_surface.py`, `tests/test_permission_pairs.py` (structure part). `security/test_auth.py` is superseded: the Go server exposes only registered methods. `test_docperm_shadow.py` and `test_reconcile_custom_docperm_permlevels.py` are dropped, because Custom DocPerm does not exist without Desk.
- **P2:** `security/test_archive_expansion_limits`, `test_chapter_authoring_scope`, `test_chapter_scorm_field_scope`, `test_course_authoring_scope`, `test_course_listing_disclosure`, `test_course_outline_scorm_scope`, `test_course_progress_idor`, `test_course_record_scope`, `test_enrollment_field_guard`, `test_enrollment_identity_fields`, `test_form_control_tag_parity`, `test_imported_course_media_privacy`, `test_lesson_course_resolution`, `test_lesson_instructor_content`, `test_lesson_move_scope`, `test_progress_course_from_lesson`, `test_scorm_path_containment`, `test_scorm_playback`, `test_serve_resource`, `test_video_watch_enrollment`. Also `tests/test_enrollment_races.py`, `test_lesson_locking.py`, `test_plugins.py`, `test_share_enrollment_patch.py`.
- **P3:** `security/test_assessment_registration`, `test_assessment_scope`, `test_assessment_submission_scope`, `test_assignment_answer_scope`, `test_assignment_self_grading`, `test_authored_content_child_row_moves`, `test_authored_content_child_rows`, `test_authored_content_parent_save_moves`, `test_authored_content_scope`, `test_blank_author_row`, `test_content_authors`, `test_question_field_scope`, `test_quiz_answer_disclosure`, `test_quiz_answer_media_privacy`, `test_quiz_authorization`, `test_quiz_submission_access`, `test_private_file_reattach`. Also `tests/test_proctoring.py`, `test_lesson_assessment_sync.py`, `test_backfill_lesson_assessment_placements.py`.
- **P4:** `security/test_batch_authoring_scope`, `test_evaluator_availability`, `test_evaluator_self_grant`, `test_program_authoring_scope`; remaining `tests/test_permission_pairs.py` live-class cases.
- **P5:** `security/test_chart_data_access`, `test_profile_details`, `test_disabled_badge_assignment`; `tests/test_command_palette.py`, `test_signup_form.py`.
- **P6:** `security/test_coupon_scope`, `test_email_account_permissions`; `tests/test_coupon_redemption.py`.

## Core (non-LMS) doctypes, by phase
These are authored as JSON under `internal/schema/doctypes/core/`, containing only the fields the LMS uses.
- **P1:** User (with the 30 fields from `lms/fixtures/custom_field.json` + `onboarding_status`), Has Role, Role, File, Notification Log, Website Settings, System Settings, Web Page
- **P2:** Comment
- **P4:** Event, Google Calendar, Print Format (stub: `name`, `html`)
- **P5:** Discussion Topic, Discussion Reply
- **P6:** Currency, Country, Address, Payment Gateway, Email Account, Email Template, Email Queue

## Cross-phase rules
- Before writing a phase plan, re-read the Python implementation for that phase's methods (`lms/lms/api.py`, `utils.py`, the doctype controllers). The Python code is the behaviour reference until P9 deletes it.
- Return shapes must match the Python methods byte-for-byte in keys and value types. Write a Go test per method asserting the keys the frontend reads, found by grepping `frontend/src` for the method name.
- A phase is done when its inventory rows are implemented, its security tests are ported and green, and its acceptance e2e passes against `make run`.
