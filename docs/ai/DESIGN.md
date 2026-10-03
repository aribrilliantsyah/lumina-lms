# DESIGN — Frappe LMS AI

Desain alur (sequence), UI, dan detail teknis modul AI. Desain visual **mengikuti design system frappe-ui yang sudah dipakai LMS** — tidak membuat bahasa visual baru.

---

## 1. Sequence Diagram

### 1.1 Tutor (RAG + streaming)

```mermaid
sequenceDiagram
    autonumber
    actor S as Siswa
    participant UI as TutorPanel.vue
    participant API as lms.ai.api.ask_tutor
    participant G as guard
    participant Q as RQ long
    participant C as context + retrieval
    participant V as ai_vectors.db
    participant P as Provider
    participant RT as Socket.IO

    S->>UI: Ketik pertanyaan
    UI->>API: POST {course, lesson, question, conversation?}
    API->>G: check(feature="tutor", user, course)
    alt ditolak
        G-->>UI: 403/429 + pesan
    end
    API->>API: simpan pesan user, buat Request Log (Queued)
    API->>Q: enqueue run_tutor(request_id)
    API-->>UI: {request_id, conversation}
    UI->>RT: subscribe lms_ai_stream (filter request_id)
    Q->>C: build_tutor_context(user, course, lesson, question)
    C->>P: embed(question)
    C->>V: KNN where course=? (k = max_context_chunks × 3)
    C->>C: filter can_access_lesson(user) + lesson gate → top k
    Q->>P: stream(system + history + context + question)
    loop token
        P-->>Q: delta
        Q->>RT: publish_realtime(user=S, seq, delta)
        RT-->>UI: render inkremental
    end
    Q->>Q: parse sitasi [n] → lesson
    Q->>Q: simpan pesan assistant, Request Log (Success, tokens, latency)
    Q->>RT: done + citations
```

### 1.2 Generate Soal (authoring, human review)

```mermaid
sequenceDiagram
    autonumber
    actor I as Instruktur
    participant D as GenerateQuestionsDialog.vue
    participant API as lms.ai.api
    participant Q as RQ long
    participant P as Provider

    I->>D: Pilih lesson, jumlah, tipe, tingkat
    D->>API: generate_questions(...)
    API-->>D: {request_id}
    Q->>P: chat(response_format=json_schema)
    P-->>Q: JSON
    Q->>Q: validasi skema · cek 1 jawaban benar untuk single · dedupe
    alt JSON invalid
        Q->>P: repair prompt (1×)
    end
    Q-->>D: done + result.questions
    I->>D: Edit / hapus / regenerate per soal
    I->>D: Simpan terpilih
    D->>API: save_generated_questions(quiz, questions)
    API->>API: has_permission(LMS Quiz, write) · sanitize · insert LMS Question + LMS Quiz Question
    API-->>D: [question names]
```

### 1.3 Grading Assist

```mermaid
sequenceDiagram
    autonumber
    actor E as Evaluator
    participant UI as GradingSuggestion.vue
    participant API as lms.ai.api
    participant Q as RQ long
    participant DB as DB

    E->>UI: Klik "Saran AI" pada submission
    UI->>API: suggest_grade(doctype, name, question?, rubric?)
    API->>API: has_permission(doctype, "write", name)
    API-->>UI: {request_id}
    Q->>Q: konteks = soal/instruksi + rubrik + jawaban (dibungkus tag)
    Q->>Q: LLM → JSON {status|marks, feedback, rationale}
    Q->>DB: insert LMS AI Grading Suggestion (applied=0)
    Q-->>UI: done + suggestion
    E->>UI: Review, ubah bila perlu, klik "Terapkan"
    UI->>API: apply_grade_suggestion(suggestion, overrides)
    API->>DB: update submission via controller · applied=1
```

### 1.4 Exercise Hint

```mermaid
sequenceDiagram
    actor S as Siswa
    participant UI as ExerciseHint.vue
    participant API as get_exercise_hint
    participant Q as RQ long
    S->>UI: "Minta hint" (level n)
    UI->>API: {exercise, code, level}
    API->>API: guard + level gating + max_hints_per_exercise
    Q->>Q: konteks = problem_statement + starter_code + code + hasil tes publik
    Q->>Q: stream → post-filter (blok kode > 8 baris di level 1–2 → ganti pesan)
    Q-->>UI: stream hint
```

## 2. Desain UI

Patokan: komponen `frappe-ui` (`Button`, `Dialog`, `TextInput`, `Textarea`, `Badge`, `Tooltip`, `LoadingIndicator`), ikon `lucide-vue-next`, skala spacing & warna token LMS (`frontend/src/.tokens-v2-ink-shift`, Tailwind config). Tidak ada gradien, glow, atau kartu besar membulat. Padat, border 1px, angka tabular.

### 2.1 Tutor Panel (Lesson.vue)

```
┌─ Lesson ──────────────────────────────────────┬─ Tanya AI ───────────── ✕ ┐
│ 2.3  Variabel dan Tipe Data                   │ ▾ Variabel & scope       │
│                                               │──────────────────────────│
│ ...konten lesson...                           │ Kamu                     │
│                                               │ Bedanya list & tuple?    │
│                                               │                          │
│                                               │ AI                       │
│                                               │ List bisa diubah [1],    │
│                                               │ tuple tidak [1][2].      │
│                                               │ [1] 2.3 Variabel  [2] 2.5│
│                                               │ 👍 👎                    │
│                                               │──────────────────────────│
│                                               │ [Tanya tentang materi… ] │
│                                               │ 38/50 hari ini     Kirim │
└───────────────────────────────────────────────┴──────────────────────────┘
```
- Lebar panel 360px, resizable; toggle via tombol di header lesson (ikon `sparkles` → **gunakan `message-circle-question`**, hindari ikon "magic").
- Mobile: `BottomSheet.vue`, tinggi 70vh.
- Sitasi = `CitationChip` (`Badge` variant subtle) → `router.push` ke lesson (`chapter.lesson`).
- Status streaming: kursor `▍` berkedip; tombol "Hentikan" menggantikan "Kirim".
- Empty state: 3 contoh pertanyaan yang diturunkan dari judul lesson (statis, bukan dari LLM).
- Shortcut: `⌘/Ctrl + J` buka/tutup; daftarkan juga ke `CommandPalette`.
- Kuota tampil sebagai teks kecil `text-ink-gray-5`, angka `tabular-nums`.

### 2.2 Generate Questions Dialog (Quizzes / QuizForm)

```
┌ Generate soal dari lesson ──────────────────────────────── ✕ ┐
│ Lesson   [2.3 Variabel dan Tipe Data        ▾]                 │
│ Jumlah   [5 ]   Tipe [☑ Choices ☐ User Input ☐ Open Ended]     │
│ Tingkat  (•) Mudah ( ) Sedang ( ) Sulit                        │
│──────────────────────────────────────────────────────────────│
│ ☑ 1  Manakah tipe data immutable?                    ↻  ✎  🗑 │
│      A ✓ tuple   B list   C dict   D set                       │
│ ☑ 2  ...                                                       │
│──────────────────────────────────────────────────────────────│
│                         [Generate ulang]  [Simpan 4 soal]      │
└──────────────────────────────────────────────────────────────┘
```
- Hasil = tabel ringkas, satu baris per soal, expand untuk edit (reuse komponen editor `LMS Question` yang ada di `pages/Questions.vue`).
- Badge kecil "AI draft" pada soal sampai disimpan.

### 2.3 Grading Suggestion (AssignmentSubmission.vue / QuizSubmission.vue)
- Blok di samping form penilaian, latar `bg-surface-gray-1`, border 1px.
- Isi: status/marks yang disarankan, tabel rubrik (`criterion | verdict | evidence`), feedback draf (editable), tombol "Terapkan" dan "Abaikan".
- Label wajib: "Saran AI — periksa sebelum menerapkan."
- Badge `suspected_injection` berwarna amber bila terdeteksi.

### 2.4 Exercise Hint (ProgrammingExercises)
- Tombol "Hint (1/3)" di toolbar editor; hint muncul sebagai callout di bawah problem statement, bertumpuk per level.

### 2.5 Settings → AI (Settings modal, mengikuti `components/Settings/*`)
- Tab: **Provider** (URL, key, model, tombol "Tes koneksi" → latency & dim), **Fitur** (toggle), **Batas**, **Privasi**, **Index** (jumlah chunk per kursus, tombol reindex, progress bar), **Pemakaian** (tabel per hari: request, token, p95, error%, 👍%).

## 3. Detail Teknis

### 3.1 Chunking
- Editor.js JSON (`Course Lesson.content`) → teks: `header` → `## `, `paragraph` → teks, `list` → `- `, `code` → fenced, `table` → baris `|`, blok `quiz`/`assignment`/`exercise`/`upload` → **dibuang**, `embed`/`youtube` → `[video: <judul>]`.
- Markdown (`body`) → hapus makro `{{ Quiz(...) }}` dll (lihat `lms_markdown_macro_renderers`).
- Pemecahan: per heading, lalu window ~500 token (≈ 2000 char) overlap 60 token.
- Header chunk: `Kursus: <title> › Bab <n>: <chapter> › Lesson <n.m>: <lesson>` dipreprend sebelum embed (meningkatkan recall).
- ID chunk: `<lesson>#<i>`; `content_hash = sha1(text)`; skip embed bila hash sama.

### 3.2 Skema vector store
```sql
CREATE TABLE chunks (
  id TEXT PRIMARY KEY, course TEXT, chapter TEXT, lesson TEXT,
  lesson_idx TEXT, title TEXT, text TEXT, content_hash TEXT,
  embedding_model TEXT, updated_at TEXT
);
CREATE INDEX chunks_course ON chunks(course);
CREATE VIRTUAL TABLE chunk_vec USING vec0(id TEXT PRIMARY KEY, embedding FLOAT[768] distance_metric=cosine);
CREATE VIRTUAL TABLE chunk_fts USING fts5(id UNINDEXED, text, tokenize='unicode61 remove_diacritics 2');
```
Retrieval hybrid: skor = 0.7·cosine + 0.3·BM25 ternormalisasi; reciprocal-rank fusion bila salah satu kosong.

### 3.3 Prompt assembly (tutor)
```
[system]   tutor.md (versi, aturan, bahasa, format sitasi)
[system]   <course>judul + intro</course>
[system]   <context> [1] (2.3 Variabel) … [2] … </context>
[history]  ≤ 6 turn terakhir, dipangkas ke 1500 token
[user]     pertanyaan
```
Budget: context ≤ 3000 token, total ≤ 6000 token (aman untuk model 8k).

### 3.4 Validasi output (`schemas.py`)
- Generate questions: tipe valid; `Choices` punya 2–10 opsi, ≥ 1 benar, tepat 1 bila tidak `multiple`; `User Input` punya ≥ 1 possibility; panjang teks ≤ 2000; dedupe dengan normalisasi lowercase+strip.
- Grade: `marks ∈ [0, marks_out_of]`, `status ∈ {Pass, Fail}`, `rationale` list ≤ 10.

### 3.5 Error & degradasi
| Kondisi | Perilaku |
|---|---|
| Provider down / timeout | Pesan generik di UI, Request Log `Error`, kuota tidak dipotong |
| `sqlite-vec` tidak ter-load | Fallback FTS5; banner admin "mode retrieval terbatas" |
| Index kosong untuk kursus | Tutor menjawab dengan peringatan "materi belum terindeks" + enqueue index |
| Socket putus | Klien polling `get_request(request_id)` tiap 2 s sampai `done` |
