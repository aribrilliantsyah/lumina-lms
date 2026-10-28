# Lumina LMS — Ekosistem DAK (SSO DAK, signup env, checkout DAK) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Peserta masuk ke Lumina dengan akun dak.co.id (SSO token sekali pakai), signup mandiri bisa dimatikan via env, dan tombol beli kursus berbayar mengarah ke checkout dak.co.id.

**Architecture:** Paket baru `internal/dakssso` (verifier murni + handler Echo) dipasang di `internal/app/app.go`. Sesi dibuat lewat `auth.CreateSession` + `auth.SetLoginCookies` yang sudah ada. Config baru dibaca di `internal/config`. Frontend hanya mengganti target tombol beli bila `boot.dak_checkout_url` ada. Enroll setelah bayar memakai API eksternal yang sudah ada (`POST /api/v1/participants/:id/enrollments`, aktor System) — tidak ada perubahan di `extapi`.

**Tech Stack:** Go 1.27, Echo v5, pgx, goose migrations (`migrations/*.sql`), testify, `internal/apptest`; Vue 3 + vitest (pnpm).

**Spec:** `docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`

**Parallel:** Independen dari plan dak.co.id dan daksara. Token test dibuat dengan signer Go lokal di test (berdasarkan test vector spec §3.1).

## Global Constraints

- Semua env baru opsional: tanpa `LMS_DAK_SSO_URL`/`LMS_DAK_SSO_SECRET` tombol & route SSO tidak ada (404); tanpa `LMS_DAK_CHECKOUT_URL` alur Billing bawaan tetap.
- `LMS_SIGNUP_DISABLED` default `0`; `.env.example` mendokumentasikan `LMS_SIGNUP_DISABLED=1` untuk deployment DAK.
- HMAC dibandingkan dengan `hmac.Equal`.
- Login password (`/api/method/login`) tidak diubah — staf tetap bisa masuk.
- Setiap task: `go test ./...` hijau (butuh `LMS_TEST_DATABASE_URL`), `golangci-lint run`, lalu commit.

## Review Focus

1. Email member DAK sama dengan email staf (Moderator/Course Creator/System Manager/Administrator) → SSO ditolak, tidak membuat sesi staf. (Task 2.)
2. User LMS yang di-disable (`enabled=0`) mencoba SSO → ditolak. (Task 2.)
3. Token yang sama dipakai dua kali (refresh/back) → kedua kali ditolak, pesan jelas + link "Coba lagi". (Task 2.)
4. `LMS_SIGNUP_DISABLED=1` tetapi admin mengubah setting `disable_signup` ke 0 di UI → signup tetap mati (POST sign_up dan halaman `/signup`). (Task 3.)
5. `return=https://evil.com` atau `//evil.com` → redirect ke LMS path, bukan keluar domain. (Task 1/2.)

---

### Task 1: Config + verifier token

**Files:**
- Modify: `internal/config/config.go` (field `SignupDisabled bool` dari `LMS_SIGNUP_DISABLED == "1"`, `DakSSOURL string` dari `LMS_DAK_SSO_URL`, `DakSSOSecret string` dari `LMS_DAK_SSO_SECRET`, `DakCheckoutURL string` dari `LMS_DAK_CHECKOUT_URL`), `internal/config/config_test.go`, `.env.example`
- Create: `internal/dakssso/token.go`
- Test: `internal/dakssso/token_test.go`

**Interfaces:**
- Produces:
  - `type Claims struct { V int; Aud, Sub, Email, Name string; Iat, Exp int64; Nonce string }` (json tag sesuai spec)
  - `var ErrInvalid = errors.New("invalid sso token")`
  - `func Verify(token, secret, audience string, now time.Time) (Claims, error)` — aturan 1–5 spec §3.1 (nonce dicek di Task 2); email di-lowercase + trim
  - `func SafeReturn(raw, fallback string) string` — aturan normalisasi spec §3.1
  - `func Sign(payloadJSON, secret string) string` — dipakai test & tooling
- [x] **Step 1: Failing tests:**
  - `Sign(vectorPayload, "test-secret") == vectorToken` (konstanta dari spec §3.1)
  - `Verify(vectorToken, "test-secret", "lms", time.Unix(1791400010,0))` → `Email == "budi@example.com"`, `Name == "Budi Santoso"`
  - pada `1791400061` → `ErrInvalid`; secret lain → `ErrInvalid`; audience `daksara` → `ErrInvalid`; `iat` > now+30 → `ErrInvalid`; token tanpa titik / base64 rusak / JSON rusak → `ErrInvalid`; `v:2` → `ErrInvalid`
  - `SafeReturn("/lms/courses/a","/lms") == "/lms/courses/a"`; `"//evil.com"`, `"https://evil.com"`, `"/\\evil"`, `""` → `"/lms"`
  - config: `LMS_SIGNUP_DISABLED=1` → `SignupDisabled == true`; tidak di-set → false
- [x] **Step 2:** `go test ./internal/dakssso/ ./internal/config/` → FAIL
- [x] **Step 3:** Implement (`base64.RawURLEncoding`, `crypto/hmac`, `crypto/sha256`)
- [x] **Step 4:** Test → PASS
- [x] **Step 5:** Commit `feat(sso): verifier token SSO DAK dan config integrasi`

### Task 2: Endpoint `/sso/dak` + tombol login

**Files:**
- Create: `migrations/00008_dak_sso_nonces.sql`, `internal/dakssso/handler.go`
- Modify: `internal/app/app.go` (pasang `dakssso.Mount(e, p, au, cfg)` sebelum `w.Mount(e)` bila `cfg.DakSSOURL != "" && cfg.DakSSOSecret != ""`), `internal/web/web.go` + `internal/web/login.html` (placeholder `{{DAK_SSO}}`: tombol "Masuk dengan akun DAK" → `/sso/dak/start?redirect-to=<redirect-to>`; kosong bila tidak dikonfigurasi), `internal/auth/auth.go` (tambah `/sso/` ke `csrfExempt` hanya bila perlu — GET tidak terkena CSRF; cek dulu)
- Modify: `internal/apptest/apptest.go` — tambah `func NewWithConfig(t *testing.T, mut func(*config.Config), areas ...domain.Area) *Env`; `New` memanggilnya dengan `mut=nil` (dipakai juga Task 3 & 4)
- Test: `internal/dakssso/handler_test.go` (pakai `apptest.NewWithConfig` untuk mengisi `DakSSOURL`/`DakSSOSecret`)

**Interfaces:**
- Consumes: Task 1; `auth.(*Auth).CreateSession(ctx, user) (*Session, error)`, `auth.(*Auth).SetLoginCookies(c, s, act, fullName, image)`, `auth.LoadActor(ctx, q, user)`, `p.Model.Insert` dengan `model.Sudo(actor.With(ctx, actor.System))` (pola `extapi.(*API).createParticipant`).
- Produces:
  - Tabel `dak_sso_nonces (nonce text PRIMARY KEY, expires_at timestamptz NOT NULL)`; sebelum insert hapus baris `expires_at < now()`
  - `GET /sso/dak/start?redirect-to=` → 302 `{LMS_DAK_SSO_URL}?return=<SafeReturn(redirect-to, "/"+LMSPath)>`
  - `GET /sso/dak?token=&return=` →
    1. `Verify` gagal → 400 HTML ("Tautan masuk tidak valid atau kedaluwarsa." + link `/sso/dak/start`)
    2. `INSERT ... ON CONFLICT DO NOTHING` nonce dengan `expires_at = exp + 60s`; 0 baris → 400 sama
    3. cari user `lower(email) = email`; tidak ada → buat `User` `{email, first_name/last_name dari name (kata pertama / sisanya), enabled:1, user_type:"Website User", roles:[LMS Student], external_id: sub}`
    4. user ditemukan tetapi `enabled=0`, nama `Administrator`/`Guest`, `user_type='System User'`, atau punya role System Manager/Moderator/Course Creator/Batch Evaluator → 403 HTML ("Akun ini tidak bisa masuk lewat DAK.")
    5. `CreateSession` + `SetLoginCookies`, update `last_login`, 302 ke `SafeReturn(return, "/"+LMSPath)`
- [x] **Step 1: Failing tests:**
  - token valid email baru → 302 ke return, cookie `sid` ter-set, user ada dengan role `LMS Student` dan `external_id = sub`; request berikutnya dengan cookie ke `GET /api/method/lms.lms.api.get_user_info` → `name` = email itu
  - token valid email user lama → tidak membuat user baru, login sebagai user itu
  - token dipakai ulang → 400
  - user Moderator → 403; user `enabled=0` → 403
  - `return=//evil.com` → Location `/lms`
  - tanpa config → `GET /sso/dak` 404 dan halaman `/login` tidak memuat "Masuk dengan akun DAK"
  - dengan config → `/login` memuat link `/sso/dak/start`
- [x] **Step 2:** `go test ./internal/dakssso/` → FAIL
- [x] **Step 3:** Implement. Test membuat token dengan `dakssso.Sign` dan payload `exp = now+60`.
- [x] **Step 4:** `go test ./...` → PASS
- [x] **Step 5:** Commit `feat(sso): login peserta lewat akun DAK`

### Task 3: Signup dimatikan via env

**Files:**
- Modify: `internal/domain/community/signup.go` (fungsi `signupDisabled(ctx, p) bool` = `p.Cfg.SignupDisabled || setting`; dipakai di `signUp` baris ~106 dan `signupData` baris ~339), `internal/domain/site/site.go:115` (`SignupDisabled` juga OR `p.Cfg.SignupDisabled`), `internal/web/web.go` + `login.html` (sembunyikan link "Sign up" bila disabled — butuh `SignupDisabled func(ctx) bool` di `Web` seperti `AppName`), `internal/domain/boot.go` (boot key `signup_disabled` agar SPA konsisten bila memakainya)
- Test: `internal/domain/community/signup_env_test.go`

**Interfaces:**
- Consumes: `config.Config.SignupDisabled` (Task 1), `p.Cfg`.
- [x] **Step 1: Failing tests** (`apptest.NewWithConfig` dari Task 2 dengan `SignupDisabled = true`):
  - setting `disable_signup = 0` + env on → POST `lms.lms.user.sign_up` → status 417 "Sign Up is disabled"
  - `GET /signup` → halaman berstatus disabled
  - `GET /login` tidak memuat `href="/signup"`
  - env off + setting 0 → signup tetap berfungsi (regresi)
- [x] **Step 2:** Run → FAIL
- [x] **Step 3:** Implement
- [x] **Step 4:** `go test ./...` → PASS
- [x] **Step 5:** Commit `feat(signup): LMS_SIGNUP_DISABLED memaksa signup mati`

### Task 4: Tombol beli kursus berbayar → checkout DAK

**Files:**
- Modify: `internal/domain/boot.go` (boot key `dak_checkout_url` = `cfg.DakCheckoutURL` bila tidak kosong), `frontend/src/components/CourseCardOverlay.vue` (cabang `paid_course && !isAdmin`: bila `window.dak_checkout_url` ada, render `<Button>` sebagai `<a :href="`${dakCheckoutUrl}/${course.data.name}/beli`">` alih-alih route `Billing`), `frontend/src/pages/Billing.vue` (bila `dak_checkout_url` ada dan `type === 'course'`, `window.location.replace` ke URL yang sama — menutup jalan masuk lewat URL langsung)
- Test: `frontend/src/tests/dakCheckout.test.ts`, `internal/domain/boot_test.go` (atau test boot yang ada)

**Interfaces:**
- Consumes: `config.Config.DakCheckoutURL`. Cara boot key sampai ke `window`: ikuti mekanisme yang sudah dipakai `lms_path` (`frontend/src/utils/basePath.js` membaca `window.lms_path`); buat `frontend/src/utils/dakCheckout.js` → `export function dakCheckoutUrl(courseName) { const b = window.dak_checkout_url; return b ? `${b.replace(/\/$/, '')}/${encodeURIComponent(courseName)}/beli` : null }`
- Catatan: batch berbayar (`BatchOverlay.vue`) dan sertifikat berbayar (`CertificationLinks.vue`) TIDAK diubah (di luar scope spec).
- [x] **Step 1: Failing tests:** vitest — `dakCheckoutUrl('go-basics')` dengan `window.dak_checkout_url='https://dak.co.id/kursus/'` → `'https://dak.co.id/kursus/go-basics/beli'`; tanpa window var → `null`; render `CourseCardOverlay` dengan kursus berbayar → link mengarah ke URL itu. Go — boot berisi `dak_checkout_url` bila env di-set, tidak ada bila kosong.
- [x] **Step 2:** `cd frontend && pnpm test` / `go test ./internal/domain/` → FAIL
- [x] **Step 3:** Implement
- [ ] **Step 4:** `make test && make test-frontend` → PASS; `make frontend` build sukses — BELUM: make test (417 pass) & make frontend build sukses, dakCheckout.test.ts (7/7) lulus, tetapi pnpm test suite penuh gagal pada 3 file lama (directives.test.ts, openExternal.test.ts, urlAttributeSafety.test.ts) dan pnpm belum tersedia di PATH
- [x] **Step 5:** Commit `feat(payment): kursus berbayar dibeli lewat dak.co.id`

### Task 5: Dokumentasi

**Files:**
- Modify: `README.md` (bagian "Integrasi dak.co.id": env, alur SSO, API key yang dibutuhkan DAK = `courses:read, participants:write, enrollments:write`, daksara = `courses:read`), `.env.example`
- [x] **Step 1:** Tulis; env persis spec §4.
- [x] **Step 2:** Commit `docs: integrasi dak.co.id`
