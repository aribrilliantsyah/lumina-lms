# DECISIONS — Frappe LMS AI (ADR)

Format: Konteks → Keputusan → Konsekuensi. Status: `Proposed` / `Accepted` / `Superseded`.

---

## ADR-001 — Modul di dalam app `lms`, bukan app Frappe terpisah
**Status:** Proposed
**Konteks:** Konteks AI harus melewati helper permission LMS (`lms.lms.permissions.can_access_lesson`, `get_lesson_gate`, `can_access_assessment`, `assessment_submission_has_permission`) dan `CHILD_ROW_MOVE_GATE`. Helper ini bukan API publik dan berubah cepat (lihat log commit keamanan terbaru). App terpisah (`lms_ai`) memudahkan rebase upstream tapi rawan drift permission.
**Keputusan:** Package `lms/ai/` di dalam app `lms`, DocType di module `LMS`. Semua hook AI di `hooks.py` diberi blok komentar `# --- AI ---` agar mudah di-rebase.
**Konsekuensi:** Konflik merge dengan upstream terlokalisasi di `hooks.py`, `Lesson.vue`, `QuizSubmission.vue`, `AssignmentSubmission.vue`, Settings. Jika kelak upstream menyediakan hook ekstensi resmi, migrasi ke app terpisah.

## ADR-002 — Vector store: SQLite + `sqlite-vec` per site
**Status:** Proposed
**Konteks:** Opsi: pgvector (butuh Postgres, mayoritas bench MariaDB), Qdrant/Chroma (service tambahan), MariaDB 11.7 VECTOR (versi baru, belum umum), SQLite. Repo sudah memakai pola SQLite terpisah (`lms/sqlite.py` → `learning.db`).
**Keputusan:** `sites/<site>/ai_vectors.db` dengan `sqlite-vec` + FTS5 untuk hybrid. Abstraksi `vectorstore.py` agar bisa diganti.
**Konsekuensi:** Nol service tambahan, isolasi multi-site otomatis, backup ikut folder site. Batas praktis ~ ratusan ribu chunk per site; di atas itu pertimbangkan Qdrant. Wheel `sqlite-vec` harus tersedia untuk Python 3.14 — verifikasi di Fase 0; fallback FTS5-only.

## ADR-003 — OpenAI-compatible API sebagai protokol baseline
**Status:** Proposed
**Konteks:** Target local-first (Ollama, llama.cpp, vLLM, LM Studio) semuanya mengekspos `/v1/chat/completions` & `/v1/embeddings`. Cloud (OpenAI, OpenRouter, Groq) juga.
**Keputusan:** Satu provider `openai_compat` via `httpx`; tanpa SDK vendor. Anthropic sebagai provider kedua opsional.
**Konsekuensi:** Dependensi minimal. Fitur khusus vendor (prompt caching, tool use native) tidak dipakai di v1. `response_format=json_schema` tidak didukung semua server → wajib ada jalur parse + repair.

## ADR-004 — Eksekusi async via RQ + `publish_realtime`, bukan SSE langsung
**Status:** Proposed
**Konteks:** Gunicorn worker Frappe sinkron; streaming SSE menahan worker selama generate (puluhan detik) dan mudah menghabiskan pool. Frappe sudah punya Socket.IO + Redis pub/sub dan pola `publish_realtime(user=...)` (dipakai notifikasi).
**Keputusan:** Endpoint enqueue job ke queue `long`, token di-stream lewat event `lms_ai_stream` ke user peminta.
**Konsekuensi:** Butuh worker `long` dan Socket.IO berjalan. Latensi tambahan ~50–150 ms per job start. Fallback polling `get_request`.

## ADR-005 — Grading AI hanya saran (human-in-the-loop)
**Status:** Proposed
**Konteks:** Nilai memengaruhi kelulusan & sertifikat; LLM bisa salah dan rentan injection dari jawaban siswa.
**Keputusan:** AI menulis ke `LMS AI Grading Suggestion` saja; nilai berubah hanya lewat `apply_grade_suggestion` oleh evaluator berwenang.
**Konsekuensi:** Ada jejak audit; tidak ada auto-grade massal di v1.

## ADR-006 — Percakapan tutor privat dari instruktur
**Status:** Proposed
**Konteks:** Instruktur ingin melihat miskonsepsi; siswa butuh ruang aman bertanya.
**Keputusan:** v1: percakapan owner-only. Instruktur mendapat agregat anonim (topik/lesson paling sering ditanya) di Fase 4.
**Konsekuensi:** Perlu job agregasi yang tidak menyimpan teks pertanyaan mentah per user di tampilan instruktur.

## ADR-007 — Package manager frontend mengikuti repo (`yarn`)
**Status:** Superseded (2026-10-02) by `docs/superpowers/specs/2026-10-02-go-backend-design.md`. Fork lepas dari upstream, jadi frontend pindah ke **pnpm**.
**Konteks:** Preferensi pribadi adalah `pnpm`, tetapi repo upstream terkunci `yarn.lock`, `package.json` script memakai `yarn`, dan CI (`.github/workflows/*`) memakai yarn.
**Keputusan:** Gunakan `yarn` di repo ini. Tidak menambah `pnpm-lock.yaml`.
**Konsekuensi:** Tidak ada drift lockfile/CI. Jika fork ini berpisah permanen dari upstream, ADR ini bisa di-supersede ke pnpm.

## ADR-008 — Tanpa tool-use / agent di v1
**Status:** Proposed
**Konteks:** Tool-use (mis. "buat lesson", "daftarkan saya") memperbesar permukaan serangan injection secara drastis.
**Keputusan:** v1 hanya generate teks/JSON; semua aksi tulis lewat UI eksplisit.
**Konsekuensi:** Fitur "agentic" ditunda; evaluasi ulang setelah eval adversarial stabil.
