# Frappe LMS AI — Dokumen Pengerjaan

Paket dokumen untuk menambahkan fitur AI (tutor RAG, authoring assistant, exercise hint, grading assist) ke Frappe LMS. Dokumen sistem LMS existing ada di [`../`](../README.md).

| Dokumen | Isi | Baca saat |
|---|---|---|
| [PRD.md](./PRD.md) | Tujuan, persona, user stories, NFR, metrik | Memahami *apa* & *kenapa* |
| [ARCHITECTURE.md](./ARCHITECTURE.md) | Komponen, struktur direktori `lms/ai/`, provider, RAG, deployment | Sebelum menulis kode |
| [SPEC.md](./SPEC.md) | DocType baru, kontrak API, event realtime, aturan bisnis, hooks | Implementasi backend/frontend |
| [DESIGN.md](./DESIGN.md) | Sequence diagram, wireframe UI, chunking, skema vector store | Implementasi alur & UI |
| [SECURITY.md](./SECURITY.md) | Threat model, aset rahasia, allowlist field, checklist PR | **Wajib** sebelum review PR |
| [PROMPTS.md](./PROMPTS.md) | Template prompt berversi + parameter | Mengubah perilaku model |
| [EVALUATION.md](./EVALUATION.md) | Test deterministik, eval kualitas, regression gate | Menulis test / mengganti model |
| [DECISIONS.md](./DECISIONS.md) | ADR-001..008 | Mempertanyakan pilihan desain |
| [PLAN.md](./PLAN.md) | Fase 0–7, task checklist, estimasi, risiko | Mengatur pekerjaan |

## Ringkasan Satu Paragraf

Modul `lms/ai/` di dalam app `lms`, mati secara default. Endpoint whitelisted meng-enqueue job RQ `long`; job membangun konteks **sebagai user peminta** (melewati `can_access_lesson` & lesson gate), mengambil chunk dari `sites/<site>/ai_vectors.db` (sqlite-vec + FTS5), memanggil provider OpenAI-compatible (default Ollama lokal), dan men-stream token via `publish_realtime(user=…)`. Kunci jawaban, test case hidden, dan catatan instruktur tidak pernah di-index atau masuk prompt. Semua aksi tulis (simpan soal, terapkan nilai) memerlukan konfirmasi manusia.

## Quick Start Dev (target setelah Fase 1)

```bash
# LLM lokal
ollama pull qwen2.5:7b-instruct && ollama pull nomic-embed-text

# bench
bench --site lms.test migrate
bench --site lms.test set-config lms_ai_fake_provider 0
bench worker --queue long    # terminal terpisah

# Desk/SPA: Settings → AI → Provider → Tes koneksi → aktifkan
```
