# Default Rupiah & Modal Onboarding Tidak Menghalangi — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** (1) Instalasi baru dan instalasi lama punya mata uang IDR aktif, dan IDR menjadi default untuk kursus berbayar. (2) Modal onboarding admin tidak lagi menutupi tombol form (Publish/Create).

**Architecture:** IDR di-seed lewat fixture `internal/install/fixtures/currency.json`, yang dibaca oleh `loadFixtures` yang sudah ada. Fixture bersifat idempotent, sehingga instalasi lama ikut terisi saat `./bin/lms migrate`. `LMS Settings.default_currency` diisi `IDR` bila kosong. Kursus berbayar baru memakai default itu. Modal onboarding dibuka dalam keadaan minimized (pill kecil di pojok) dan tidak pernah menutupi area konten saat pertama muncul.

**Tech Stack:** Go (Echo v5), Vue 3 + frappe-ui (vendored di `frontend/vendor/framework-ui`), Vitest, PostgreSQL.

**Spec:** permintaan user 2026-11-03: "LMS beri default Rupiah"; temuan E2E: dropdown Currency kosong karena tabel `currency` 0 baris; `[data-testid="onboarding-help-modal"]` (`fixed z-50 right-0 w-80 h-[calc(100%-80px)]`, `frontend/vendor/framework-ui/src/components/Onboarding/HelpModal.vue:3-6`) menutupi tombol aksi form di kanan layar.

## Global Constraints

- Branch kerja dari `feat/integration`. Jangan push, merge, atau buat MR.
- Doctype `Currency` (`internal/schema/doctypes/core/currency.json`): field `currency_name` (= name), `enabled`, `fraction`, `fraction_units`, `symbol`, `number_format`.
- Nilai IDR persis: `currency_name: "IDR"`, `enabled: 1`, `fraction: "Sen"`, `fraction_units: 100`, `symbol: "Rp"`, `number_format: "#.###,##"`.
- Jangan mengaktifkan atau menambah mata uang lain. Mata uang yang sudah ada di DB tidak boleh diubah.
- `default_currency` hanya diisi bila kosong. Jangan menimpa pilihan admin.
- Test DB butuh `LMS_TEST_DATABASE_URL`: salin `.env` dari `../../lumina-go/.env`, lalu `set -a; . ./.env; set +a`. Tanpa itu test DB di-skip, dan skip ≠ lulus.
- Frontend: `cd frontend && npx pnpm@9 install && npx pnpm@9 test` (pnpm tidak ada di PATH).

## Review Focus

1. Instalasi lama yang sudah punya baris `currency` lain (mis. USD) → IDR ditambahkan, USD tidak diubah, `default_currency` admin tidak tertimpa.
2. `install.Run` dijalankan dua kali → tetap 1 baris IDR (idempotent).
3. Kursus berbayar baru tanpa memilih currency → tersimpan `IDR`.
4. Modal onboarding di viewport 1280×720: tombol paling kanan di header form kursus bisa diklik tanpa menutup modal.
5. Admin yang sudah membuka (memaksimalkan) modal tetap bisa melihatnya penuh. Hanya kondisi awal yang berubah.

---

### Task 1: Seed IDR dan default currency

**Files:**
- Create: `internal/install/fixtures/currency.json`
- Modify: `internal/install/install.go` (setelah `loadFixtures`, isi `LMS Settings.default_currency = "IDR"` bila kosong)
- Modify (bila ada pola default currency di frontend): `frontend/src/pages/Courses/CoursePublishSettings.vue` atau tempat field currency kursus dibuat. Cari `currency` di `frontend/src/pages/Courses`. Saat `paid_course` diaktifkan dan `currency` kosong, isi dari `default_currency` (`lms.lms.api.get_lms_settings`, field `default_currency`), atau `IDR` bila kosong.
- Test: `internal/install/install_test.go` (buat bila belum ada; ikuti pola `testutil.NewDB`/`apptest` yang ada)

- [x] **Step 1: Failing tests**
  - `TestInstallSeedsRupiah`: setelah `install.Run` → tepat satu `Currency` `IDR` dengan semua nilai di Global Constraints; `LMS Settings.default_currency == "IDR"`.
  - `TestInstallIsIdempotentForCurrency`: `Run` dua kali → masih 1 baris IDR.
  - `TestInstallKeepsAdminDefaultCurrency`: set `default_currency = "USD"` (insert USD dulu) → `Run` → tetap `USD`, dan IDR ada.
- [x] **Step 2: Run** `go test -count=1 ./internal/install/...` → FAIL.
- [x] **Step 3: Implement** fixture dan default.
- [x] **Step 4: Frontend default** (bila ada field currency yang bisa kosong): test Vitest bahwa mengaktifkan paid course dengan currency kosong mengisi `IDR`.
- [x] **Step 5: Run** `go test -count=1 ./...` dan frontend test → PASS. Jalankan `go build -o bin/lms ./cmd/lms && ./bin/lms migrate` di worktree dengan `.env` worktree, lalu cek `select * from currency` di DB dev: IDR ada.
- [x] **Step 6: Commit** `feat(currency): Rupiah default untuk kursus berbayar`

### Task 2: Modal onboarding tidak menutupi form

**Files:**
- Modify: `frontend/src/components/Sidebar/AppSidebar.vue:91-129` (cara `showHelpModal` dan `minimize` diinisialisasi)
- Modify bila perlu: `frontend/vendor/framework-ui/src/components/Onboarding/help.ts` (state `minimize`)
- Test: `frontend/src/tests/` (Vitest, ikuti pola test komponen yang ada)

**Perilaku:**
- Saat onboarding aktif dan halaman pertama dibuka, modal tampil **minimized** (bar kecil di pojok kanan bawah, tidak menutupi header/tombol form).
- Klik bar → maximize seperti sekarang. Pilihan ini diingat di `localStorage` (`lms-onboarding-help-minimized`), sehingga reload mengikuti pilihan terakhir.
- Saat maximized, modal memberi ruang: tidak menutupi tombol aksi header halaman. Gunakan `top` di bawah header aplikasi, atau kurangi tinggi, pilih yang paling sedikit mengubah vendor. Catat pilihannya di laporan.

- [x] **Step 1: Failing test** `onboardingHelpStartsMinimized`: mount `AppSidebar` sebagai System Manager dengan onboarding belum selesai → modal ada dan `minimize === true`. Setelah toggle → `localStorage` tersimpan dan mount ulang mengikuti nilai itu.
- [x] **Step 2: Implement.**
- [x] **Step 3: Run** `npx pnpm@9 test` → tidak ada kegagalan baru (baseline: 3 test ratchet lama gagal di `directives.test.ts`, `openExternal.test.ts`, `urlAttributeSafety.test.ts`).
- [x] **Step 4: UI test** (skill webapp-testing): build frontend (`npx pnpm@9 build`), lalu `go build -o bin/lms ./cmd/lms`, jalankan dari worktree di **port 3348** (`LMS_PORT=3348`). Login sebagai System Manager (pakai `e2e-admin@example.com` bila ada, atau buat user lewat `./bin/lms user add`). Buka form edit kursus `e2e-kursus-berbayar` di 1280×720 dan klik tombol paling kanan di header → klik berhasil. Screenshot minimized dan maximized ke `/tmp/navika-ui/lms-onboarding/`.
- [x] **Step 5: Commit** `fix(onboarding): modal bantuan mulai minimized, tidak menutupi form`
