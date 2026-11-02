# Help Center per Audiens — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Learner dan guest hanya melihat panduan penggunaan non-teknis; staf melihat panduan authoring; hanya System Manager yang melihat panduan setup dan teknis.

**Architecture:** Audiens ditetapkan di outline yang hardcoded di `internal/domain/site/docs.go:47-57` (tidak ada frontmatter). Level viewer dihitung dari `actor`. Index, search, sidebar, prev/next, dan URL langsung disaring dengan aturan yang sama. Artikel yang tersembunyi mengembalikan 404 yang sama dengan slug tak dikenal. Konten learner berupa file Markdown baru di `internal/helpdocs/content/`.

**Tech Stack:** Go (Echo), `html/template`, Goldmark + Bluemonday, `internal/apptest`.

**Spec:** permintaan user 2026-11-02. Audit: `/docs` dan `/docs/:slug` publik tanpa cek peran (`internal/domain/site/site.go:62-64`, `docs.go:165-205`). Test `TestHelpCenterRendersEveryArticleWithoutFrappeLinks` (`internal/domain/site/site_test.go:66-88`) mengharuskan guest melihat semua artikel.

## Global Constraints

- Branch kerja dibuat dari `feat/integration`. Jangan push, merge, atau buat MR.
- Bahasa konten: **Inggris**, sama dengan 17 artikel yang ada dan UI Lumina.
- Artikel learner: normatif dan non-teknis. Tidak boleh ada env var, perintah shell, kode, kunci API, konfigurasi peran, atau URL admin. Hanya mendeskripsikan perilaku yang benar-benar ada di UI (cek di `frontend/src`).
- Tautan antar-artikel learner hanya ke slug `learner-*`.
- Fail-closed: artikel yang tidak ada di outline dianggap Admin.
- Test DB butuh `LMS_TEST_DATABASE_URL`. Tanpa itu test di-skip, dan skip **bukan** bukti lulus.

## Review Focus

1. Learner/guest membuka `/docs/setting-up-email` langsung → 404 (bukan 403, supaya keberadaan artikel tidak bocor).
2. Learner mencari "SMTP" atau "API key" → tidak ada hasil dari artikel staf/admin.
3. Prev/next di artikel learner tidak pernah menautkan artikel di luar level viewer.
4. Respons dengan isi berbeda per peran tidak di-cache bersama oleh proxy: `Cache-Control: private, no-cache` + `Vary: Cookie`.
5. Course Creator tanpa System Manager → melihat authoring, tidak melihat Administration.

---

### Task 1: Konten panduan learner — **worker**

**Files (Create, semua di `internal/helpdocs/content/`):**

| Slug / file | H1 | Isi minimum |
|---|---|---|
| `learner-getting-started.md` | `# Getting started` | Masuk (email/password, dan tombol "Sign in with DAK account" bila tersedia), halaman utama, mencari kursus |
| `learner-taking-a-course.md` | `# Taking a course` | Daftar kursus gratis, kursus berbayar (dibayar lewat halaman checkout yang ditunjuk), membuka lesson, progres |
| `learner-batches-and-live-classes.md` | `# Batches and live classes` | Bergabung ke batch, jadwal, mengikuti live class, pengumuman |
| `learner-quizzes-and-assignments.md` | `# Quizzes and assignments` | Mengerjakan kuis, melihat nilai, mengirim tugas, latihan pemrograman dari sisi learner |
| `learner-certificates.md` | `# Certificates` | Kapan sertifikat terbit, unduh, cara orang lain memverifikasi |
| `learner-account.md` | `# Your account` | Profil, ganti password (bila tersedia), notifikasi |

- [x] **Step 1:** Baca alur learner di `frontend/src/pages` dan `frontend/src/routes.js` untuk tiap topik. Catat perilaku nyata, jangan mengarang fitur.
- [x] **Step 2:** Tulis 6 file. Paragraf pertama = ringkasan 1-2 kalimat (dipakai sebagai summary, maksimal 160 karakter). Pakai H2 untuk langkah, karena H2 menjadi daftar isi.
- [x] **Step 3:** Cek larangan: `grep -nEi "\.env|curl|api key|smtp|LMS_|System Manager|/api/" internal/helpdocs/content/learner-*.md` → tidak ada hasil.
- [x] **Step 4:** Commit `git commit -m "docs(help): panduan learner non-teknis"`

### Task 2: Filter audiens di Help Center — **Navika**

**Files:**
- Modify: `internal/domain/site/docs.go` (outline, `Article`, handler)
- Modify: `internal/domain/site/site_test.go:66-88` (ganti test lama)

**Interfaces:**
- Produces:
  - `type Audience int` dengan `AudienceLearner`, `AudienceStaff`, `AudienceAdmin` (urutan naik).
  - `Article.Audience Audience`.
  - `func viewerAudience(a actor.Actor) Audience`: `a.IsSystemManager()` → Admin; `common.IsStaff(a)` → Staff; selain itu (termasuk guest) → Learner.
- Outline baru:

| Section | Audience | Slugs |
|---|---|---|
| Learner guides | Learner | `learner-getting-started`, `learner-taking-a-course`, `learner-batches-and-live-classes`, `learner-quizzes-and-assignments`, `learner-certificates`, `learner-account` |
| Getting started | Staff | `introduction` |
| Courses | Staff | `create-a-course`, `add-a-chapter`, `add-a-lesson` |
| Batches & programs | Staff | `create-a-batch`, `create-a-live-class`, `add-a-program` |
| Assessments | Staff | `quizzes`, `assignments`, `programming-exercises` |
| Certification | Staff | `issue-a-certificate` |
| Administration | Admin | `setting-up`, `roles`, `custom-certificate-templates`, `setting-up-email`, `setting-up-payment-gateway`, `lumina-api` |

- [ ] **Step 1: Failing tests** (`apptest`, user via `env.User`):
  - `TestHelpCenterLearnerSeesOnlyLearnerGuides`: guest dan `LMS Student` → semua `learner-*` 200; `create-a-course` dan `setting-up-email` → 404; index tidak memuat judul staf/admin.
  - `TestHelpCenterStaffSeesAuthoringNotAdministration`: `Course Creator` → `create-a-course` 200, `lumina-api` 404.
  - `TestHelpCenterSystemManagerSeesEverything`: `System Manager` → semua 23 artikel 200, tanpa `frappe`/`erpnext`, semua tautan `/docs/<slug>` lokal resolve.
  - `TestHelpCenterSearchRespectsAudience`: guest `/docs?q=SMTP` → tidak memuat `setting-up-email`.
  - `TestHelpCenterPrevNextRespectsAudience`: halaman `learner-account` (terakhir di level learner) tidak menautkan slug non-learner.
  - `TestHelpCenterResponsesArePrivate`: header `Cache-Control` memuat `private`, `Vary` memuat `Cookie`.
  - `TestLearnerGuidesLinkOnlyLearnerGuides`: tautan `/docs/<slug>` di artikel `learner-*` hanya ke `learner-*`.
- [ ] **Step 2: Run** `go test -count=1 ./internal/domain/site/...` (dengan `LMS_TEST_DATABASE_URL`) → FAIL.
- [ ] **Step 3: Implement** audiens di outline, fail-closed untuk slug di luar outline, filter di index/search/sidebar/prev-next, 404 untuk artikel di atas level, dan header private/Vary.
- [ ] **Step 4: Run** `go test -count=1 ./...` → PASS (tanpa skip DB).
- [ ] **Step 5: Commit** `git commit -m "feat(help): batasi panduan sesuai peran"`

## Di luar plan ini

- Onboarding `HelpModal` untuk System Manager (`AppSidebar.vue:415-493`) tidak diubah; semua artikelnya tetap terlihat oleh System Manager.
- Ikon Help Center di sidebar tetap untuk semua pengguna, karena sekarang membuka panduan sesuai peran.
