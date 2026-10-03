# SPEC — Frappe LMS AI

Spesifikasi data model, kontrak API, event realtime, dan aturan bisnis modul AI. Konvensi mengikuti kode existing: DocType `LMS *`, endpoint `@frappe.whitelist(methods=["POST"])`, indentasi tab, type hints wajib pada parameter whitelisted.

---

## 1. DocType Baru

### 1.1 `LMS AI Settings` (Single)
| Field | Type | Default | Keterangan |
|---|---|---|---|
| `enabled` | Check | 0 | Master switch |
| **Provider** (Section) | | | |
| `provider` | Select `OpenAI Compatible\nAnthropic` | OpenAI Compatible | |
| `base_url` | Data | `http://127.0.0.1:11434/v1` | |
| `api_key` | Password | — | Opsional untuk lokal |
| `chat_model` | Data | `qwen2.5:7b-instruct` | |
| `fast_model` | Data | — | Opsional, untuk tugas ringan (judul percakapan, klasifikasi) |
| `embedding_model` | Data | `nomic-embed-text` | Ganti → reindex penuh |
| `embedding_dim` | Int | 768 | Read-only, terisi saat tes koneksi |
| `request_timeout` | Int | 120 | detik |
| `allow_external_egress` | Check | 0 | Wajib dicentang jika `base_url` bukan loopback/LAN privat |
| **Features** (Section) | | | |
| `enable_tutor` | Check | 1 | |
| `enable_authoring` | Check | 1 | |
| `enable_grading_assist` | Check | 0 | |
| `enable_exercise_hint` | Check | 1 | |
| **Limits** (Section) | | | |
| `requests_per_minute` | Int | 10 | per user |
| `daily_request_quota_student` | Int | 50 | |
| `daily_request_quota_staff` | Int | 300 | Course Creator / Evaluator |
| `max_output_tokens` | Int | 1024 | |
| `max_context_chunks` | Int | 6 | top-k retrieval |
| `max_hints_per_exercise` | Int | 3 | |
| **Privacy** (Section) | | | |
| `log_prompts` | Check | 0 | Simpan prompt+respons penuh di Request Log (untuk debug) |
| `conversation_retention_days` | Int | 90 | Dihapus scheduler daily |
| `log_retention_days` | Int | 180 | |

Permission: read/write hanya `System Manager`. `api_key` tidak pernah dikirim ke klien.

### 1.2 `LMS AI Conversation`
| Field | Type | Keterangan |
|---|---|---|
| `user` | Link User | owner, wajib |
| `course` | Link LMS Course | wajib |
| `lesson` | Link Course Lesson | lesson terakhir saat bertanya |
| `title` | Data | dibuat `fast_model` dari pertanyaan pertama |
| `messages` | Table `LMS AI Message` | |
| `last_activity` | Datetime | index |

`has_permission`: hanya `user == session.user` atau `System Manager`. **Instruktur tidak** bisa membaca (PRD §8.1).
`permission_query_conditions`: `user = %(session_user)s`.

### 1.3 `LMS AI Message` (child, `istable=1`)
| Field | Type |
|---|---|
| `role` | Select `user\nassistant` |
| `content` | Long Text (Markdown, disanitasi saat render) |
| `citations` | JSON — `[{n, lesson, title, chapter_idx}]` |
| `request` | Link LMS AI Request Log |

Tambahkan ke `CHILD_ROW_MOVE_GATE` di `hooks.py` (`"LMS AI Conversation": {"validate": CHILD_ROW_MOVE_GATE}`).

### 1.4 `LMS AI Request Log`
| Field | Type | Keterangan |
|---|---|---|
| `user` | Link User | |
| `feature` | Select `tutor\ngenerate_questions\ngenerate_outline\nsummarize\ngrade\nhint` | |
| `status` | Select `Queued\nRunning\nSuccess\nError\nCancelled\nBlocked` | |
| `course` / `reference_doctype` / `reference_name` | Link / Link DocType / Dynamic Link | |
| `provider`, `model`, `prompt_version` | Data | |
| `prompt_tokens`, `completion_tokens` | Int | estimasi bila provider tidak melapor |
| `latency_ms`, `ttft_ms` | Int | |
| `error` | Small Text | tanpa stack trace ke klien |
| `prompt` / `response` | Long Text | hanya jika `log_prompts=1` |

Read: `System Manager`; user bisa read miliknya sendiri (untuk status). Tidak ada write dari klien.

### 1.5 `LMS AI Feedback`
`request` (Link), `user`, `rating` (Select `up\ndown`), `reason` (Select `wrong\nunhelpful\nunsafe\nleak\nother`), `comment` (Small Text). Satu per (`request`, `user`).

### 1.6 `LMS AI Grading Suggestion`
| Field | Type |
|---|---|
| `reference_doctype` | Select `LMS Assignment Submission\nLMS Quiz Submission` |
| `reference_name` | Dynamic Link |
| `question` | Link LMS Question (untuk Open Ended per-baris) |
| `suggested_status` | Select `Pass\nFail` (assignment) |
| `suggested_marks` / `marks_out_of` | Float / Int (quiz) |
| `feedback` | Text Editor |
| `rationale` | JSON — `[{criterion, verdict, evidence}]` |
| `applied` / `applied_by` / `applied_on` | Check / Link User / Datetime |
| `request` | Link LMS AI Request Log |

Permission mengikuti `assessment_submission_has_permission` level write (evaluator/instruktur kursus). Siswa **tidak** bisa membaca.

## 2. Kontrak API

Semua: `POST /api/method/lms.ai.api.<fn>`, header `X-Frappe-CSRF-Token`, bukan Guest. Error memakai `frappe.throw` dengan exception terketik:

| Exception | HTTP | Kode `exc_type` |
|---|---|---|
| `AIDisabledError` | 403 | fitur/modul mati |
| `AIForbiddenContextError` | 403 | sedang kuis/proctoring, tidak enroll |
| `AIRateLimitError` | 429 | rate limit / kuota |
| `AIProviderError` | 502 | provider gagal (pesan generik) |

### 2.1 Tutor
**`ask_tutor(course: str, lesson: str, question: str, conversation: str | None = None) -> dict`**
- Validasi: `len(question) ≤ 2000`; `can_access_lesson(lesson, user=session.user)`; lesson ∈ course.
- Return: `{"request_id": str, "conversation": str}` — jawaban datang via realtime.

**`get_conversations(course: str) -> list[dict]`** — `[{name, title, last_activity}]` milik user.
**`get_conversation(name: str) -> dict`** — messages + citations.
**`delete_conversation(name: str) -> None`**

### 2.2 Authoring (role: `Course Creator`/`Moderator`/`System Manager` **dan** write pada target)
**`generate_questions(lesson: str, count: int = 5, types: list[str] = ["Choices"], difficulty: str = "medium", language: str | None = None) -> dict`**
- `count ∈ [1, 20]`, `types ⊆ {"Choices","User Input","Open Ended"}`.
- Cek: `frappe.has_permission("Course Lesson", "write", lesson)`.
- Hasil (realtime `done` payload, `result`):
```json
{"questions": [{
  "type": "Choices",
  "question": "…",
  "options": [{"text": "…", "is_correct": true, "explanation": "…"}],
  "possibilities": [],
  "marks": 1,
  "source_chunks": ["lesson-x#3"]
}]}
```
- **Tidak** membuat `LMS Question`. Klien menyimpan lewat `save_generated_questions` setelah review.

**`save_generated_questions(quiz: str, questions: list[dict]) -> list[str]`**
- Cek write pada `LMS Quiz`. Map `options[i]` → `option_{i+1}`, `is_correct_{i+1}`, `explanation_{i+1}` (maks 10), `possibilities` → `possibility_{1..10}`. Sanitasi via `sanitize_rich_text`. Tambah baris `LMS Quiz Question`.

**`generate_outline(course: str, chapters: int = 5, lessons_per_chapter: int = 4) -> dict`** → `{"chapters":[{"title","lessons":[{"title","summary"}]}]}`. Tidak menulis apa pun.

**`summarize_lesson(lesson: str, style: str = "bullets") -> dict`** → `{"summary_md": str}`.

### 2.3 Grading Assist (role: evaluator/instruktur kursus, cek `has_permission(..., "write")`)
**`suggest_grade(doctype: str, name: str, question: str | None = None, rubric: str | None = None) -> dict`**
- `doctype="LMS Assignment Submission"`: hanya `type ∈ {"Text","URL"}`; untuk `URL` model hanya melihat URL, **tidak** fetch.
- `doctype="LMS Quiz Submission"`: wajib `question` (baris `Open Ended`).
- Output:
```json
{"suggestion": "AIGS-0001",
 "status": "Pass", "marks": 3, "marks_out_of": 5,
 "feedback": "…",
 "rationale": [{"criterion": "…", "verdict": "met|partial|missing", "evidence": "kutipan jawaban"}]}
```
**`apply_grade_suggestion(suggestion: str, overrides: dict | None = None) -> None`** — menulis ke submission lewat controller existing (bukan `db_set`), set `applied=1`.

### 2.4 Exercise Hint
**`get_exercise_hint(exercise: str, code: str, level: int = 1) -> dict`**
- `level ∈ {1,2,3}`; level N butuh level N-1 sudah diminta (Redis counter per user/exercise).
- Konteks: `problem_statement`, `starter_code`, kode siswa, hasil tes **publik** terakhir. Tidak pernah menyertakan test case `hidden=1`.
- Output streaming teks; post-filter menolak blok kode > 8 baris di level 1–2.

### 2.5 Umum
**`cancel(request_id: str) -> None`** — hanya pemilik request.
**`submit_feedback(request_id: str, rating: str, reason: str | None = None, comment: str | None = None) -> None`**
**`get_request(request_id: str) -> dict`** — fallback polling bila socket putus: `{status, content_so_far, result, error}`; hanya pemilik.
**`get_status() -> dict`** — `{enabled, features, quota_remaining}` (juga di bootinfo).

### 2.6 Admin (`System Manager`)
**`test_connection() -> dict`** — `{chat_ok, embed_ok, embedding_dim, latency_ms}`.
**`reindex(course: str | None = None) -> dict`** — enqueue; return `{job_id}`.
**`get_usage(from_date: str, to_date: str) -> dict`** — agregat per fitur/hari.

Semua endpoint baru **tidak boleh** `allow_guest=True`; `lms/tests/guest_endpoints.txt` tidak berubah.

## 3. Event Realtime

Event: `lms_ai_stream`, dikirim dengan `user=<requester>` (bukan room publik).
```json
{"request_id": "…", "seq": 12, "delta": "teks", "done": false}
{"request_id": "…", "seq": 40, "done": true,
 "result": {"citations": [{"n":1,"lesson":"…","title":"…","chapter_idx":"2.3"}]},
 "usage": {"prompt_tokens": 1830, "completion_tokens": 212}}
{"request_id": "…", "done": true, "error": {"code": "provider_error", "message": "AI sedang tidak tersedia"}}
```
Klien mengurutkan berdasar `seq`, mengabaikan duplikat.

## 4. Aturan Bisnis

1. **Scope konteks tutor** = lesson pada kursus yang sama yang lolos `can_access_lesson(user=requester)`; jika `enforce_lesson_completion`/sequential aktif, lesson setelah posisi terbuka user dikecualikan.
2. **Lesson preview** (`include_in_preview=1`) boleh menjadi konteks hanya bila user boleh membaca lesson tersebut — tutor tetap butuh enrollment (PRD US-1.1).
3. **Kuis aktif**: tutor & hint ditolak bila Redis key `lms_ai:quiz_open:<user>` ada (TTL = `duration` kuis atau 2 jam). Key di-set di `lms.lms.utils.get_quiz_with_questions` (saat siswa memuat kuis) dan dihapus di `lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz`. Kuis `enable_scheduling=1` yang sedang dalam jendela `schedule_start..schedule_end` pada kursus yang sama juga memblokir tutor untuk kursus itu.
4. **Bahasa**: jawaban mengikuti bahasa pertanyaan; fallback ke `frappe.local.lang`.
5. **Sitasi**: setiap klaim faktual dari materi wajib `[n]`; jawaban tanpa sitasi saat konteks tersedia ditandai `ungrounded=1` di log.
6. **Kuota** dihitung saat enqueue; request yang `Blocked`/`Error` provider tidak memotong kuota.
7. **Retensi**: scheduler `daily` menghapus `LMS AI Conversation` > `conversation_retention_days` dan Request Log > `log_retention_days`.
8. Hapus user (`on_trash User`) → hapus conversation, feedback, dan anonimkan Request Log.

## 5. Hooks yang Ditambahkan (`lms/hooks.py`)

```python
doc_events["Course Lesson"] = {
	"on_update": "lms.ai.indexer.enqueue_lesson",
	"on_trash": "lms.ai.indexer.remove_lesson",
}
doc_events["LMS AI Conversation"] = {"validate": CHILD_ROW_MOVE_GATE}
scheduler_events["daily"] += [
	"lms.ai.indexer.reconcile",
	"lms.ai.retention.purge",
]
has_permission |= {
	"LMS AI Conversation": "lms.ai.permissions.conversation_has_permission",
	"LMS AI Grading Suggestion": "lms.ai.permissions.suggestion_has_permission",
	"LMS AI Request Log": "lms.ai.permissions.request_log_has_permission",
}
permission_query_conditions |= {
	"LMS AI Conversation": "lms.ai.permissions.conversation_query",
	"LMS AI Grading Suggestion": "lms.ai.permissions.suggestion_query",
	"LMS AI Request Log": "lms.ai.permissions.request_log_query",
}
extend_bootinfo += ["lms.ai.api.extend_bootinfo"]
```
Catatan: `doc_events["Course Lesson"]` belum ada; jika nanti ada entri lain, gabungkan, jangan timpa.
Update `lms/tests/docperms.json` snapshot setelah DocType baru dibuat.
