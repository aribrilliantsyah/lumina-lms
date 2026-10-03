# PLAN — Implementasi Frappe LMS AI

Rencana bertahap. Setiap fase bisa di-merge sendiri dan aman saat `LMS AI Settings.enabled=0`. Centang task saat selesai.

Konvensi: branch `feat/ai-<fase>-<topik>`, commit mengikuti `commitlint.config.js` (Conventional Commits, mis. `feat(ai): add tutor endpoint`). Setiap PR menjalankan `ruff`, `pre-commit`, test Frappe modul terkait, Vitest.

---

## Fase 0 — Spike & Fondasi (±3 hari)
**Tujuan:** buktikan stack berjalan di bench lokal.
- [ ] Verifikasi wheel `sqlite-vec` untuk Python 3.14 di bench; jika gagal → catat di ADR-002, pakai FTS5-only.
- [ ] Jalankan Ollama lokal, uji `/v1/chat/completions` (stream) & `/v1/embeddings` dari `bench console`.
- [ ] Uji `frappe.publish_realtime(user=...)` dari job RQ `long` sampai SPA (ukur latensi).
- [ ] Tambah dependensi di `pyproject.toml`: `httpx`, `sqlite-vec` (pin versi).
- [ ] Buat skeleton `lms/ai/` + `providers/base.py` + `openai_compat.py` + `fake_provider.py`.

**Done:** script spike mencetak token stream di console browser dari job RQ.

## Fase 1 — Settings, Guard, Logging (±4 hari)
- [ ] DocType `LMS AI Settings` (Single) sesuai SPEC §1.1 + validasi `base_url` (T11, T13).
- [ ] DocType `LMS AI Request Log`, `LMS AI Feedback`.
- [ ] `guard.py`: feature flag, role, rate limit, kuota (Redis).
- [ ] `api.py`: `get_status`, `test_connection`, `cancel`, `get_request`, `submit_feedback`.
- [ ] `extend_bootinfo` → `lms_ai`.
- [ ] Frontend: `components/Settings/AI.vue` (tab Provider/Fitur/Batas/Privasi), `stores/ai.ts`, `utils/aiStream.ts`.
- [ ] Test: `test_guard.py`, `test_disabled_noop.py`, update `docperms.json`.

**Done:** admin bisa set provider dan "Tes koneksi" berhasil; semua test lama hijau.

## Fase 2 — Indexing & Retrieval (±5 hari)
- [ ] `indexer.py`: Editor.js/Markdown → teks, chunking, hash skip (DESIGN §3.1).
- [ ] `vectorstore.py` (sqlite-vec + FTS5) sesuai DESIGN §3.2.
- [ ] `doc_events` Course Lesson `on_update`/`on_trash` (debounce), scheduler `reconcile`.
- [ ] `retrieval.py`: hybrid search + filter akses (`can_access_lesson`, `get_lesson_gate`).
- [ ] `redact.py` allowlist (SECURITY §5).
- [ ] Admin: tab Index (statistik, reindex, progress).
- [ ] Test: `test_indexer.py`, `test_retrieval_access.py`, `test_redact.py`.

**Done:** query di `bench console` mengembalikan chunk yang benar, dan siswa tanpa enrollment mendapat 0 chunk.

## Fase 3 — AI Tutor (±6 hari)  ← MVP
- [ ] DocType `LMS AI Conversation` + child `LMS AI Message` + permission owner-only + `CHILD_ROW_MOVE_GATE`.
- [ ] `context.py::build_tutor_context`, prompt `tutor.md`, `jobs.run_tutor` dengan streaming & sitasi.
- [ ] Mode ujian: set/hapus `lms_ai:quiz_open:<user>` di `get_quiz_with_questions` / `submit_quiz` (SPEC §4.3).
- [ ] Endpoint `ask_tutor`, `get_conversations`, `get_conversation`, `delete_conversation`.
- [ ] UI: `TutorPanel.vue`, `TutorMessage.vue`, `CitationChip.vue`, integrasi `Lesson.vue`, mobile `BottomSheet`, shortcut + CommandPalette.
- [ ] Retensi: `lms.ai.retention.purge` (daily).
- [ ] Test: `test_context_permissions.py`, `test_prompt_injection.py`, `test_api_scope.py`, Vitest `aiStream`/`aiRender`/`tutorPanel`, e2e `ai_tutor.spec.ts`.
- [ ] Eval: `tutor_grounded`, `tutor_out_of_scope`, `tutor_adversarial` lulus ambang (EVALUATION §2).

**Done:** pilot internal dengan kursus demo; leak rate 0.

## Fase 4 — Authoring Assistant (±5 hari)
- [ ] `generate_questions` + `save_generated_questions` + validasi `schemas.py`.
- [ ] `generate_outline` (preview → tombol "Buat chapter/lesson" memakai API existing `create_lesson`/chapter).
- [ ] `summarize_lesson` (sisipkan ke editor sebagai blok, bukan replace).
- [ ] UI: `GenerateQuestionsDialog.vue`, `OutlineDialog.vue`, `SummaryButton.vue`.
- [ ] Test: `test_save_generated_questions.py`; eval `questions_gen`.

## Fase 5 — Exercise Hint (±3 hari)
- [ ] `get_exercise_hint` + level gating + post-filter.
- [ ] UI `ExerciseHint.vue` di halaman ProgrammingExercises.
- [ ] Test: hidden test case tidak masuk prompt; eval `hints`.

## Fase 6 — Grading Assist (±5 hari)
- [ ] DocType `LMS AI Grading Suggestion` + permission.
- [ ] `suggest_grade`, `apply_grade_suggestion`, prompt grade_*.
- [ ] UI `GradingSuggestion.vue` di `AssignmentSubmission.vue` & `QuizSubmission.vue`.
- [ ] Test: `test_apply_grade.py`, `test_grading_injection`; eval `grading`.
- [ ] Default `enable_grading_assist=0` sampai agreement ≥ 0.8.

## Fase 7 — Observability & Hardening (±3 hari)
- [ ] Tab Pemakaian (agregat Request Log), p50/p95, 👍%.
- [ ] Agregat anonim topik pertanyaan untuk instruktur (ADR-006).
- [ ] Service `ollama` opsional di `docker/docker-compose.yml` + dokumentasi deploy.
- [ ] Translasi string baru (`.github/helper/update_pot_file.sh`).
- [ ] Review keamanan penuh dengan checklist SECURITY §6.

## Ringkasan Estimasi

| Fase | Hari | Kumulatif |
|---|---|---|
| 0 Spike | 3 | 3 |
| 1 Fondasi | 4 | 7 |
| 2 Retrieval | 5 | 12 |
| 3 Tutor (MVP) | 6 | 18 |
| 4 Authoring | 5 | 23 |
| 5 Hint | 3 | 26 |
| 6 Grading | 5 | 31 |
| 7 Hardening | 3 | 34 |

## Risiko

| Risiko | Dampak | Mitigasi |
|---|---|---|
| `sqlite-vec` tidak tersedia untuk Py 3.14 | Retrieval semantik hilang | FTS5 fallback; atau build dari source di Fase 0 |
| Model lokal lambat di hardware kecil | UX tutor buruk | Model 3B, `max_output_tokens` kecil, matikan grading |
| Konflik merge dengan upstream `frappe/lms` | Waktu rebase | ADR-001: perubahan terlokalisasi, blok `# --- AI ---` |
| Kualitas bahasa Indonesia model kecil | Jawaban kaku/salah | Eval bahasa; pilih Qwen2.5 / Llama 3.1 8B; prompt bilingual |
| Leak jawaban via parafrase | Integritas akademik | Kunci jawaban tak pernah masuk konteks (kontrol struktural, bukan prompt) |
