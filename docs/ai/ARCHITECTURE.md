# ARCHITECTURE — Frappe LMS AI

Dokumen ini menjelaskan bagaimana modul AI ditanam ke arsitektur Frappe LMS yang sudah ada (lihat [../ARCHITECTURE.md](../ARCHITECTURE.md)). Prinsip: **tambah lapisan, jangan ubah jalur lama**.

---

## 1. Gambaran Besar

```mermaid
flowchart TD
    subgraph SPA["Vue 3 SPA (frontend/src)"]
        TutorPanel["AI/TutorPanel.vue"]
        AuthoringUI["AI/GenerateQuestionsDialog.vue<br/>AI/OutlineDialog.vue"]
        GradingUI["AI/GradingSuggestion.vue"]
        HintUI["AI/ExerciseHint.vue"]
        AdminUI["Settings/AI.vue"]
    end

    subgraph Backend["Frappe app: lms"]
        API["lms/ai/api.py<br/>@frappe.whitelist"]
        Guard["lms/ai/guard.py<br/>feature flag · role · quota · rate limit"]
        Ctx["lms/ai/context.py<br/>permission-aware context builder"]
        Retr["lms/ai/retrieval.py"]
        Prompts["lms/ai/prompts/*.md + registry"]
        Prov["lms/ai/providers/<br/>openai_compat · anthropic · ..."]
        Jobs["lms/ai/jobs.py (RQ)"]
        Index["lms/ai/indexer.py"]
        Audit["LMS AI Request Log"]
    end

    subgraph Data
        DB[(MariaDB / Postgres)]
        Vec[(sites/&lt;site&gt;/ai_vectors.db<br/>SQLite + sqlite-vec)]
        Redis[(Redis: queue · cache · pub/sub)]
    end

    LLM["LLM server<br/>Ollama / llama.cpp / vLLM / cloud"]

    TutorPanel & AuthoringUI & GradingUI & HintUI --> API
    AdminUI --> API
    API --> Guard --> Jobs
    Jobs --> Ctx --> Retr --> Vec
    Ctx --> DB
    Jobs --> Prompts
    Jobs --> Prov --> LLM
    Jobs --> Audit --> DB
    Jobs -- "publish_realtime(ai_stream)" --> Redis --> SocketIO["Socket.IO"] --> SPA
    DB -- "doc_events on_update" --> Index --> Vec
    Index --> Prov
```

### Alur ringkas
1. SPA memanggil endpoint whitelisted (`lms.ai.api.*`), **selalu POST**.
2. `guard` memeriksa: modul aktif, fitur aktif, role, kuota, rate limit, konteks (mis. sedang kuis).
3. Endpoint meng-enqueue job RQ (`queue="long"`) dan mengembalikan `request_id` segera.
4. Job membangun konteks **dengan identitas user peminta** (`frappe.set_user` tidak dipakai; semua cek pakai `user=` eksplisit), memanggil provider dengan streaming.
5. Token di-stream ke klien lewat `frappe.publish_realtime(event="lms_ai_stream", user=<requester>, ...)`.
6. Hasil akhir + metrik ditulis ke `LMS AI Request Log`.

## 2. Struktur Direktori (baru)

```
lms/
└── ai/
    ├── __init__.py
    ├── api.py               # endpoint whitelisted (tipis)
    ├── guard.py             # feature flags, role, quota, rate limit
    ├── context.py           # bangun konteks per fitur, permission-aware
    ├── retrieval.py         # embed query → vector search → rerank → filter akses
    ├── indexer.py           # chunking + embedding lesson; doc_events handler
    ├── vectorstore.py       # wrapper sqlite-vec (ai_vectors.db)
    ├── redact.py            # buang field rahasia sebelum masuk prompt
    ├── jobs.py              # entry RQ: run_tutor, run_generate, run_grade, run_hint
    ├── streaming.py         # publish_realtime chunking + cancel
    ├── schemas.py           # skema output JSON (pydantic-free, dict validator)
    ├── providers/
    │   ├── base.py          # Protocol: chat(), stream(), embed()
    │   ├── openai_compat.py # Ollama, llama.cpp, vLLM, LM Studio, OpenAI
    │   └── anthropic.py     # opsional
    ├── prompts/
    │   ├── registry.py
    │   ├── tutor.md
    │   ├── generate_questions.md
    │   ├── generate_outline.md
    │   ├── summarize_lesson.md
    │   ├── grade_open_ended.md
    │   ├── grade_assignment.md
    │   └── exercise_hint.md
    └── tests/
        ├── test_guard.py
        ├── test_context_permissions.py
        ├── test_redact.py
        ├── test_retrieval_access.py
        ├── test_prompt_injection.py
        └── fixtures/fake_provider.py

lms/lms/doctype/
    ├── lms_ai_settings/                 # Single
    ├── lms_ai_conversation/
    ├── lms_ai_message/                  # child of conversation
    ├── lms_ai_request_log/
    ├── lms_ai_feedback/
    └── lms_ai_grading_suggestion/

frontend/src/
    ├── components/AI/
    │   ├── TutorPanel.vue
    │   ├── TutorMessage.vue
    │   ├── CitationChip.vue
    │   ├── GenerateQuestionsDialog.vue
    │   ├── OutlineDialog.vue
    │   ├── SummaryButton.vue
    │   ├── GradingSuggestion.vue
    │   └── ExerciseHint.vue
    ├── components/Settings/AI.vue
    ├── stores/ai.ts                     # state percakapan + subscription stream
    └── utils/aiStream.ts                # socket listener, buffer, cancel
```

Kenapa di dalam app `lms` (bukan app terpisah): butuh akses langsung ke helper permission privat (`lms.lms.permissions.can_access_lesson`, `get_lesson_gate`, `can_access_assessment`) dan test harness keamanan yang sudah ada. Lihat ADR-001.

## 3. Komponen Backend

### 3.1 Provider Layer
```python
class LLMProvider(Protocol):
    def chat(self, messages: list[dict], *, model: str, temperature: float,
             max_tokens: int, response_format: dict | None = None) -> ChatResult: ...
    def stream(self, messages: list[dict], **kw) -> Iterator[str]: ...
    def embed(self, texts: list[str], *, model: str) -> list[list[float]]: ...
```
- `openai_compat` cukup untuk Ollama (`http://localhost:11434/v1`), llama.cpp server, vLLM, LM Studio, OpenAI, Groq, OpenRouter.
- Klien HTTP: `httpx` (sudah transitif di Frappe) dengan timeout connect 5 s / read 120 s, retry 2× untuk 429/5xx dengan backoff.
- API key disimpan di field `Password` pada `LMS AI Settings`, dibaca via `get_password()` hanya di dalam job.

### 3.2 Retrieval (RAG)
- **Unit index**: chunk dari `Course Lesson.content` (Editor.js JSON) / `body` (Markdown) → teks polos; ~500 token, overlap 60.
- **Metadata per chunk**: `course`, `chapter`, `lesson`, `lesson_idx` (`"chapter.lesson"`), `include_in_preview`, `content_hash`, `embedding_model`.
- **Tidak di-index**: `instructor_content`, `instructor_notes`, field `permlevel ≥ 1`, test case, opsi `is_correct_*`, `explanation_*`, `possibility_*`, attachment privat, paket SCORM.
- **Store**: `sites/<site>/ai_vectors.db` (SQLite + ekstensi `sqlite-vec`), mengikuti pola `learning.db` yang sudah dipakai `lms/sqlite.py`. Satu file per site → isolasi multi-tenant alami.
- **Query**: filter metadata `course = ?` **sebelum** KNN, lalu hasil top-k disaring lagi dengan `can_access_lesson(lesson, user=requester)` dan `get_lesson_gate(course)` untuk sequential learning.
- **Fallback** bila `sqlite-vec` tidak tersedia: BM25 dari SQLite FTS5 (modul AI tetap jalan, kualitas turun).

### 3.3 Indexer
- `doc_events["Course Lesson"]["on_update"]` → `lms.ai.indexer.enqueue_lesson` (debounce 30 s via Redis key).
- `on_trash` → hapus chunk.
- `LMS Course` `on_update` saat `published` berubah → reindex metadata.
- Scheduler `daily` → `lms.ai.indexer.reconcile` (hash diff, sapu lesson yatim).
- Ganti `embedding_model` di settings → reindex penuh (job `long`, progress via realtime).

### 3.4 Guard
Urutan cek (gagal cepat, murah dulu):
1. `LMS AI Settings.enabled` dan flag fitur.
2. User bukan Guest, punya role yang diizinkan fitur.
3. Konteks terlarang: ada `LMS Quiz Submission` aktif / kuis proctored terbuka → tutor & hint ditolak (lihat SECURITY.md §4).
4. Rate limit Redis: `lms_ai:rl:<user>` token bucket (default 10 req/menit).
5. Kuota harian: `lms_ai:quota:<user>:<YYYYMMDD>` (request & token).

### 3.5 Jobs & Streaming
- Semua panggilan LLM berjalan di RQ `long` (`timeout=300`).
- Event realtime: `lms_ai_stream` dengan payload `{request_id, seq, delta, done, error}`; dikirim per ~40 karakter / 100 ms untuk menekan overhead Socket.IO.
- Cancel: klien memanggil `lms.ai.api.cancel(request_id)` → set Redis flag; loop stream memeriksa flag per chunk.
- Fitur non-chat (generate, grade) memakai `response_format=json_schema` bila provider mendukung, fallback ke parsing JSON + 1× repair prompt.

## 4. Komponen Frontend
- `stores/ai.ts` (Pinia): percakapan aktif per kursus, map `request_id → buffer`, status streaming.
- `utils/aiStream.ts`: subscribe `lms_ai_stream` via socket yang sama dengan `stores/notifications.js`.
- Render jawaban: `markdown-it` (sudah dependensi) → **wajib** lewat sanitizer yang sama dengan rich content (`utils/sanitizeRichHTML.ts`), tanpa HTML mentah dari model.
- `TutorPanel` di-mount di `pages/Lesson.vue` sebagai side panel (desktop) / `BottomSheet.vue` (mobile).
- Visibilitas UI dikendalikan bootinfo: `extend_bootinfo` menambah `lms_ai = {enabled, features}` — tanpa key/provider.

## 5. Deployment

| Mode | Provider | Catatan |
|---|---|---|
| Local-first (default) | Ollama di host yang sama / LAN | `base_url=http://127.0.0.1:11434/v1`, chat `qwen2.5:7b-instruct` / `llama3.1:8b`, embed `nomic-embed-text` / `bge-m3` |
| CPU-only / hardware kecil | llama.cpp server | Model ≤ 3B (`qwen2.5:3b`), matikan F3 grading, `max_tokens` kecil |
| Cloud | OpenAI-compatible / Anthropic | Wajib persetujuan admin atas data egress (checkbox di settings) |

- Worker: tambahkan minimal 1 worker `long` khusus (`bench worker --queue long`) agar job AI tidak menahan import kursus / progress recalculation.
- Docker: tambahkan service `ollama` opsional di `docker/docker-compose.yml`.
- Dependensi Python baru: `httpx` (pin eksplisit), `sqlite-vec`, `tiktoken`-free token estimator (heuristik char/4) agar tidak menambah wheel berat.

## 6. Keputusan Kunci (ringkas)
| Topik | Pilihan | ADR |
|---|---|---|
| Lokasi kode | Modul di dalam app `lms` | ADR-001 |
| Vector store | SQLite + sqlite-vec per site | ADR-002 |
| Protokol provider | OpenAI-compatible sebagai baseline | ADR-003 |
| Eksekusi | Async RQ + realtime stream, bukan SSE langsung | ADR-004 |
| Grading | Suggest-only, human-in-the-loop | ADR-005 |
