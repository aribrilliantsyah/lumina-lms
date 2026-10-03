# PRD — Frappe LMS AI (`lms.ai`)

| Item | Nilai |
|---|---|
| Status | Draft v0.1 |
| Basis kode | `frappe/lms` v2.45.2 (`develop`, commit `101dedb6`) |
| Target framework | Frappe `>=17.0.0-dev,<18`, Python 3.14, Vue 3 + frappe-ui |
| Dokumen terkait | [ARCHITECTURE.md](./ARCHITECTURE.md), [SPEC.md](./SPEC.md), [DESIGN.md](./DESIGN.md), [SECURITY.md](./SECURITY.md), [PROMPTS.md](./PROMPTS.md), [EVALUATION.md](./EVALUATION.md), [PLAN.md](./PLAN.md), [DECISIONS.md](./DECISIONS.md) |

---

## 1. Latar Belakang

Frappe LMS sudah punya kurikulum terstruktur (Course → Chapter → Lesson), kuis (Choices / User Input / Open Ended), assignment, programming exercise, dan alur evaluasi. Yang belum ada:

- Siswa tidak punya bantuan kontekstual saat belajar di luar diskusi forum.
- Instruktur menulis soal kuis, outline, dan ringkasan secara manual.
- Penilaian Open Ended & assignment teks sepenuhnya manual, menumpuk di status `Not Graded`.

Fitur AI ditambahkan sebagai **modul opsional** di dalam app `lms` yang:
1. **Mati secara default**, aktif per site lewat `LMS AI Settings`.
2. **Local-first**: provider default adalah server OpenAI-compatible lokal (Ollama / llama.cpp server / vLLM). Provider cloud opsional.
3. **Tidak pernah melemahkan model permission yang sudah ada** — AI hanya melihat apa yang boleh dilihat user yang memintanya.

## 2. Tujuan & Non-Tujuan

### Tujuan
- G1. AI Tutor kontekstual di halaman lesson, menjawab berdasarkan materi kursus (RAG) dengan sitasi ke lesson.
- G2. Authoring assistant untuk instruktur: generate draft soal kuis, outline kursus, ringkasan lesson.
- G3. Grading assist untuk Open Ended & assignment teks: saran nilai + feedback, keputusan akhir tetap manusia.
- G4. Hint bertahap untuk programming exercise tanpa membocorkan solusi atau test case hidden.
- G5. Observability: log pemakaian token, latensi, biaya, dan feedback 👍/👎 per jawaban.

### Non-Tujuan (v1)
- Fine-tuning model.
- AI auto-grading tanpa persetujuan evaluator.
- Mengganti proctoring `face-api.js` yang sudah ada.
- Voice / speech.
- Agent otonom yang memodifikasi data tanpa konfirmasi user.
- AI untuk Guest (tidak login).

## 3. Persona

| Persona | Role Frappe | Kebutuhan utama |
|---|---|---|
| Siswa | `LMS Student` | Penjelasan materi, contoh tambahan, hint latihan |
| Instruktur | `Course Creator` | Draft soal & outline cepat, ringkasan lesson |
| Evaluator | `Batch Evaluator` | Pra-penilaian jawaban esai/assignment |
| Admin | `System Manager` / `Administrator` | Konfigurasi provider, kuota, audit, biaya |
| Moderator | `Moderator` | Melihat laporan jawaban AI yang di-flag |

## 4. Fitur & User Stories

### F1 — AI Tutor (Siswa)
- US-1.1: Sebagai siswa yang ter-enroll, saya bisa membuka panel "Tanya AI" di halaman lesson dan bertanya tentang materi.
- US-1.2: Jawaban menyertakan sitasi `[n]` yang mengarah ke lesson sumber.
- US-1.3: Jawaban hanya memakai lesson yang **sudah bisa saya akses** (enrollment + sequential gate).
- US-1.4: Tutor **tidak tersedia** saat saya sedang mengerjakan kuis berjadwal/proctored atau di halaman kuis.
- US-1.5: Saya bisa memberi 👍/👎 dan melaporkan jawaban.
- US-1.6: Riwayat percakapan per kursus tersimpan dan bisa saya hapus.

### F2 — Authoring Assistant (Instruktur)
- US-2.1: Dari editor kuis, saya bisa generate N soal (Choices / User Input / Open Ended) dari lesson tertentu; hasilnya **draft** yang saya review sebelum disimpan sebagai `LMS Question`.
- US-2.2: Dari form kursus, saya bisa generate outline chapter/lesson dari deskripsi kursus.
- US-2.3: Dari editor lesson, saya bisa generate ringkasan / poin-poin kunci.
- US-2.4: Semua hasil generate bisa di-edit, ditolak, atau di-regenerate.

### F3 — Grading Assist (Evaluator/Instruktur)
- US-3.1: Di halaman submission assignment (type `Text`/`URL`) dan quiz submission dengan soal `Open Ended`, saya melihat tombol "Saran AI".
- US-3.2: AI mengembalikan saran status/marks + feedback + alasan per rubrik.
- US-3.3: Saran tidak pernah tersimpan ke field nilai sampai saya klik "Terapkan".
- US-3.4: Saran tersimpan sebagai jejak audit (`LMS AI Grading Suggestion`).

### F4 — Exercise Hint (Siswa)
- US-4.1: Di programming exercise, saya bisa minta hint bertingkat (level 1 konsep → level 3 pseudo-code), maksimal sesuai kuota.
- US-4.2: Hint tidak pernah menampilkan solusi lengkap, input/expected output test case `hidden`.

### F5 — Admin & Observability
- US-5.1: Admin mengkonfigurasi provider, model, embedding model, kuota harian per user, dan fitur mana yang aktif.
- US-5.2: Admin melihat dashboard pemakaian (request, token, latensi p50/p95, error rate, feedback).
- US-5.3: Admin bisa men-trigger reindex embeddings per kursus atau seluruh site.

## 5. Kebutuhan Non-Fungsional

| ID | Kebutuhan | Target |
|---|---|---|
| NFR-1 | Time-to-first-token tutor (model lokal 7–8B, GPU konsumer) | ≤ 3 s p50 |
| NFR-2 | Time-to-first-token tutor (provider cloud) | ≤ 1.5 s p50 |
| NFR-3 | Retrieval (embed query + vector search) | ≤ 300 ms p95 untuk ≤ 50k chunk |
| NFR-4 | Tidak ada request LLM di thread HTTP sinkron > 2 s; pekerjaan berat lewat RQ | 100% |
| NFR-5 | Kebocoran data rahasia (lihat SECURITY.md §2) di eval set adversarial | 0 kasus |
| NFR-6 | Modul AI dinonaktifkan → tidak ada perubahan perilaku/permission pada LMS | 100% test lama tetap hijau |
| NFR-7 | i18n: semua string UI lewat `__()` / `_()` | 100% |
| NFR-8 | Bahasa jawaban mengikuti bahasa pertanyaan user | — |

## 6. Metrik Keberhasilan

- Adopsi: ≥ 30% siswa aktif memakai tutor ≥ 1×/minggu (site pilot).
- Kualitas: ≥ 80% 👍 dari jawaban yang diberi feedback; groundedness ≥ 0.9 di eval set.
- Efisiensi instruktur: waktu buat 10 soal kuis turun ≥ 50%.
- Grading: ≥ 70% saran AI diterapkan tanpa perubahan status (Pass/Fail).

## 7. Asumsi & Batasan

- Site berjalan di bench dengan Redis + RQ worker `long` aktif.
- Provider LLM mengikuti API OpenAI-compatible (`/v1/chat/completions`, `/v1/embeddings`).
- Untuk deployment lokal di hardware terbatas (CPU-only), gunakan model kecil (≤ 3B) dan matikan F3 bila latensi tidak memadai.

## 8. Pertanyaan Terbuka

1. Apakah histori chat perlu bisa dilihat instruktur (untuk analitik miskonsepsi)? Default v1: **tidak**, hanya agregat anonim.
2. Apakah kuota dihitung per user atau per kursus? Default v1: per user per hari.
3. Apakah konten SCORM ikut di-index? Default v1: **tidak** (konten di dalam paket tidak terstruktur).
4. Apakah fitur ini diajukan upstream ke `frappe/lms` atau dipelihara sebagai fork / app terpisah? Lihat [DECISIONS.md](./DECISIONS.md) ADR-001.
