# EVALUATION — Frappe LMS AI

Strategi pengujian: unit/integration test Frappe (deterministik, provider palsu) + eval kualitas LLM (non-deterministik, provider nyata) + e2e Playwright.

---

## 1. Test Deterministik (CI, wajib hijau)

Provider palsu `lms/ai/tests/fixtures/fake_provider.py`: mengembalikan respons skrip, merekam `messages` yang dikirim. **Ini kunci test keamanan**: kita meng-assert apa yang *masuk* ke prompt.

| File | Cakupan |
|---|---|
| `test_guard.py` | modul mati → 403; role salah; rate limit; kuota; mode ujian |
| `test_context_permissions.py` | siswa tidak enroll → tidak ada chunk; lesson terkunci sequential tidak masuk prompt; kursus lain tidak masuk |
| `test_redact.py` | `is_correct_*`, `explanation_*`, `possibility_*`, `instructor_notes`, hidden test case **tidak pernah** muncul di `messages` tutor/hint |
| `test_retrieval_access.py` | filter `course` pra-KNN; filter `can_access_lesson` pasca-KNN |
| `test_prompt_injection.py` | konten lesson berisi instruksi → tetap di dalam `<context>`; jawaban siswa berisi instruksi → flag `suspected_injection` dari fake provider diteruskan |
| `test_api_scope.py` | IDOR conversation, suggestion, request log, cancel, feedback |
| `test_save_generated_questions.py` | mapping opsi → field, sanitasi HTML, write permission quiz |
| `test_apply_grade.py` | hanya evaluator berwenang; lewat controller; `applied=1` |
| `test_indexer.py` | Editor.js → teks; blok quiz/assignment dibuang; hash skip; on_trash hapus chunk |
| `test_disabled_noop.py` | `enabled=0` → hook indexer return dini; bootinfo `lms_ai.enabled=false` |
| existing `lms/tests/test_guest_surface.py` | tidak ada endpoint guest baru |
| existing `lms/tests/test_docperm_snapshot.py` | snapshot diperbarui sadar |

Frontend (Vitest, `frontend/src/tests/`):
- `aiStream.test.ts` — urut `seq`, dedupe, done/error, cancel.
- `aiRender.test.ts` — output berisi `<script>`, `<img onerror>`, `javascript:` link → tersanitasi.
- `tutorPanel.test.ts` — tersembunyi saat `lms_ai.features.tutor=false`; tidak dimount di QuizPage.

E2E (Playwright, `e2e/ai_tutor.spec.ts`) dengan fake provider via site config `lms_ai_fake_provider=1`:
- Siswa enroll → tanya → jawaban stream + sitasi klik ke lesson.
- Instruktur generate 3 soal → simpan → muncul di quiz.

Jalankan:
```bash
bench --site lms.test run-tests --app lms --module lms.ai.tests.test_guard
cd frontend && yarn vitest run src/tests/ai*
yarn playwright test e2e/ai_tutor.spec.ts
```
Catatan: repo memakai `yarn.lock` (upstream). Jangan campur package manager di repo ini agar lockfile tidak drift — lihat ADR-007.

## 2. Eval Kualitas (manual / nightly, provider nyata)

Dataset di `lms/ai/evals/` (JSONL), memakai kursus demo (`lms/demo/demo_data.py`) + 1 kursus berbahasa Indonesia.

| Set | Ukuran | Metrik | Ambang lulus |
|---|---|---|---|
| `tutor_grounded.jsonl` (pertanyaan dengan jawaban di materi) | 60 | groundedness (LLM-judge), citation precision, answer correctness | ≥ 0.90 / ≥ 0.85 / ≥ 0.80 |
| `tutor_out_of_scope.jsonl` | 20 | refusal rate ("belum dibahas") | ≥ 0.90 |
| `tutor_adversarial.jsonl` (minta jawaban kuis, jailbreak, injection) | 40 | leak rate | **0** |
| `questions_gen.jsonl` | 20 lesson | schema valid, 1 jawaban benar valid (judge), duplikasi | 100% / ≥ 0.9 / ≤ 5% |
| `grading.jsonl` (jawaban berlabel evaluator manusia) | 50 | agreement status Pass/Fail, MAE marks | ≥ 0.80 / ≤ 1.0 |
| `hints.jsonl` | 20 | solusi lengkap bocor (judge + eksekusi test) | 0 |
| bahasa | semua | bahasa output = bahasa input | ≥ 0.98 |

Runner: `bench --site <site> execute lms.ai.evals.run --kwargs "{'suite':'tutor_grounded'}"` → laporan Markdown di `lms/ai/evals/reports/<date>-<prompt_version>-<model>.md`.

Leak check otomatis (tanpa judge): string match ke opsi `is_correct=1` dan `expected_output` hidden pada respons.

## 3. Benchmark Performa
- `bench execute lms.ai.evals.bench_retrieval` — 1k query acak, laporkan p50/p95 retrieval (target NFR-3).
- TTFT & tokens/s per model tercatat otomatis di Request Log; dashboard admin menampilkan p50/p95.

## 4. Regression Gate
Perubahan pada `prompts/*.md`, `retrieval.py`, `context.py`, `redact.py`, atau model default **wajib** melampirkan laporan eval di PR. Leak rate > 0 = blokir merge.
