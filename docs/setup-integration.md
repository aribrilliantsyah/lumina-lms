# Setup Integrasi dak.co.id · Lumina LMS · daksara.com

Panduan menyalakan integrasi tiga aplikasi. Kontrak teknis lengkap ada di
`docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`.

```
                    SSO (token 60 dtk)                 SSO (token 60 dtk)
   Lumina LMS  <──────────────────────  dak.co.id  ──────────────────────>  daksara.com
       ▲          checkout kursus ────>  (pusat)   <──── Partner API (Basic Auth):
       │          <── auto-enroll           │             webinar, registrasi, QRIS
       └──── API key (courses:read) ────────┼──────────────────────────────── ┘
                                       payment hook
```

## Status saat ini (environment lokal)

Sudah dikerjakan otomatis:

| Item | Status |
|---|---|
| Secret SSO dak.co.id ↔ LMS (`SSO_LMS_SECRET` = `LMS_DAK_SSO_SECRET`) | dibuat, sudah sama di kedua `.env` |
| Secret SSO dak.co.id ↔ daksara (`SSO_DAKSARA_SECRET` = `DAK_SSO_SECRET`) | dibuat, sudah sama di kedua `.env` |
| `PAYMENT_STATUS_API_TOKEN` dak.co.id | dibuat |
| URL antar-aplikasi di ketiga `.env` | diisi (lihat port di bawah) |
| `LMS_SIGNUP_DISABLED=1` | diisi |
| `LMS_BASE_URL`, `WEBINAR_BASE_URL` lama di daksara | dihapus |
| Migrasi dak.co.id (091–093) dan LMS (00008) | sudah jalan |

Port lokal:

| Aplikasi | URL lokal |
|---|---|
| dak.co.id | http://localhost:3333 |
| daksara.com | http://localhost:3334 |
| Lumina LMS | http://localhost:3335 (dipindah dari 3333 karena bentrok dengan dak.co.id) |

**Yang masih harus Anda isi (dari dashboard):**

| `.env` | Key | Sumber |
|---|---|---|
| `NodeJS/revampwebdak/.env` | `LMS_API_KEY` | Langkah 1 — API key LMS "dak.co.id" |
| `Go/daksara/.env` | `LMS_API_KEY` | Langkah 1 — API key LMS "daksara" |
| `Go/daksara/.env` | `DAK_API_PASSWORD` | Langkah 2 — password API Klien dak.co.id |

Secret yang dibuat otomatis tidak perlu disentuh. Jangan menyalinnya ke chat atau commit; `.env` sudah di-ignore git.

---

## Urutan setup

**LMS → dak.co.id → daksara → uji.** LMS dulu, karena dak.co.id butuh API key dari LMS.

Jalankan ketiga aplikasi dulu (masing-masing di terminal sendiri):

```bash
cd ~/Documents/Repos/Go/lumina-go        && make run      # http://localhost:3335 (build frontend dulu; selanjutnya cukup ./bin/lms serve)
cd ~/Documents/Repos/NodeJS/revampwebdak && npm run dev   # http://localhost:3333
cd ~/Documents/Repos/Go/daksara          && make run      # http://localhost:3334
```

### Langkah 1 — Lumina LMS: buat 2 API key

1. Login admin LMS: http://localhost:3335/login (pakai email/password admin; tombol "Masuk dengan akun DAK" hanya untuk peserta).
2. Buka **Settings → API Keys → New key**.

**Key A — untuk dak.co.id**

| Field | Isi |
|---|---|
| Name | `dak.co.id` |
| Scopes | ✔ Read courses · ✔ Manage participants · ✔ Manage enrollments |
| Allowed IP addresses | kosong (lokal) / IP server dak.co.id (produksi) |
| Allowed origins | kosong |
| Rate limit | biarkan default |

Simpan → salin key `lmk_...` (hanya tampil sekali) → isi ke:

```
# NodeJS/revampwebdak/.env
LMS_API_KEY=lmk_...
```

**Key B — untuk daksara**

| Field | Isi |
|---|---|
| Name | `daksara` |
| Scopes | ✔ Read courses (saja) |
| Allowed IP addresses | kosong (lokal) / IP server daksara (produksi) |
| Allowed origins | kosong |

Salin key → isi ke:

```
# Go/daksara/.env
LMS_API_KEY=lmk_...
```

3. Pastikan kursus berbayar di LMS: buka kursus → setting **Paid course** dicentang dan **Course price** diisi. Harga ini yang dipakai dak.co.id saat checkout. Kursus harus **Published** agar muncul di daksara.

### Langkah 2 — dak.co.id: buat API Klien untuk daksara

1. Restart dak.co.id (agar `LMS_API_KEY` terbaca).
2. Login dashboard: http://localhost:3333/login (role Super Admin/Admin).
3. Buka **Dashboard → API Klien → Tambah**.

| Field | Isi |
|---|---|
| Nama | `daksara.com` |
| Username | `daksara` (harus sama dengan `DAK_API_USERNAME` di daksara, sudah diisi `daksara`) |
| Scope | ✔ `webinars:read` · ✔ `registrations:write` |
| Aktif | ✔ |

Simpan → password tampil **sekali** → isi ke:

```
# Go/daksara/.env
DAK_API_PASSWORD=...
```

Kalau password hilang: di daftar API Klien klik **Ganti password** pada baris klien → isi ulang.

4. **Dashboard → Metode Pembayaran**: pastikan ada metode **QRIS** yang aktif dengan **gambar QR** ter-upload (dan rekening bank bila perlu). Ini yang tampil di halaman bayar kursus dan di daksara.

### Langkah 3 — daksara

Tidak ada form. Restart daksara setelah `LMS_API_KEY` dan `DAK_API_PASSWORD` terisi.

Cek cepat:

```bash
# kredensial Partner API benar → 200 dan scopes tampil
curl -s -u "daksara:<DAK_API_PASSWORD>" http://localhost:3333/api/v1/partner/me

# API key LMS benar → 200 dan daftar kursus
curl -s -H "Authorization: Bearer <LMS_API_KEY daksara>" http://localhost:3335/api/v1/courses | head -c 300
```

### Langkah 4 — Uji alur end-to-end

1. **Akun otomatis di LMS** — daftar member baru di http://localhost:3333/peserta/register → verifikasi email → buka halaman peserta mana pun sekali → cek di LMS (**Settings → Users**) email itu muncul.
2. **Login SSO ke LMS** — logout admin di LMS → http://localhost:3335/login → **Masuk dengan akun DAK** → kembali ke LMS sudah login sebagai member.
3. **Beli kursus** — di LMS buka kursus berbayar → tombol beli → diarahkan ke dak.co.id → halaman nominal + QRIS. Tandai lunas lewat salah satu:
   - **Dashboard → Order Kursus** → buka order → status **Paid**; atau
   - payment hook:
     ```bash
     curl -X POST http://localhost:3333/api/v1/event-payments/status \
       -H "Authorization: Bearer <PAYMENT_STATUS_API_TOKEN>" \
       -H "Content-Type: application/json" \
       -d '{"orderId":"COURSE-xxxxxxxx-...","status":"paid"}'
     ```
   Hasil: kolom *enrolled* di Order Kursus terisi, dan member bisa membuka lesson di LMS.
4. **Webinar dari daksara** — http://localhost:3334/webinar menampilkan event dak.co.id → **Daftar** pada webinar berbayar → login lewat DAK → konfirmasi → QRIS tampil → tandai paid di dak.co.id (Dashboard → Acara → peserta → status pembayaran) → status di daksara berubah otomatis (±10 detik).
5. **Pelatihan dari LMS** — http://localhost:3334/pelatihan menampilkan kursus LMS; tombol kursus berbayar mengarah ke `http://localhost:3333/kursus/<id>/beli`.

---

## Produksi

Sama dengan lokal, hanya URL dan secret baru. **Jangan pakai secret lokal di produksi** — buat ulang:

```bash
openssl rand -hex 32   # SSO_LMS_SECRET  = LMS_DAK_SSO_SECRET
openssl rand -hex 32   # SSO_DAKSARA_SECRET = DAK_SSO_SECRET
openssl rand -hex 32   # PAYMENT_STATUS_API_TOKEN (bila belum ada)
```

**dak.co.id**
```
SSO_LMS_CALLBACK_URL=https://lms.dak.co.id/sso/dak
SSO_LMS_SECRET=<secret 1>
SSO_DAKSARA_CALLBACK_URL=https://daksara.com/sso/dak
SSO_DAKSARA_SECRET=<secret 2>
LMS_URL=https://lms.dak.co.id
LMS_API_URL=https://lms.dak.co.id/api/v1
LMS_API_KEY=<Key A dari LMS produksi>
PAYMENT_STATUS_API_TOKEN=<token>
```
lalu `node ace migration:run --force`.

**Lumina LMS**
```
LMS_SIGNUP_DISABLED=1
LMS_DAK_SSO_URL=https://dak.co.id/sso/lms
LMS_DAK_SSO_SECRET=<secret 1>
LMS_DAK_CHECKOUT_URL=https://dak.co.id/kursus
LMS_COOKIE_SECURE=1
```
lalu `./bin/lms migrate`.

**daksara.com**
```
DAK_URL=https://dak.co.id
DAK_API_USERNAME=daksara
DAK_API_PASSWORD=<dari API Klien dak.co.id produksi>
DAK_SSO_SECRET=<secret 2>
DAK_WEBINAR_FORMAT=
LMS_URL=https://lms.dak.co.id
LMS_API_KEY=<Key B dari LMS produksi>
APP_ENV=production
```

Ulangi Langkah 1–2 di dashboard produksi (API key & API Klien produksi terpisah dari lokal), isi Allowed IP addresses di API key LMS dengan IP server, dan pastikan jam server tersinkron NTP (token SSO hanya berlaku 60 detik).

---

## Troubleshooting

| Gejala | Penyebab | Perbaikan |
|---|---|---|
| `/webinar` daksara berisi data contoh | `DAK_API_USERNAME` kosong | isi env, restart |
| `/webinar` kosong, log `unauthorized` | `DAK_API_PASSWORD` salah / klien nonaktif | **Ganti password** di API Klien, isi ulang env |
| `/pelatihan` berisi data contoh / kosong | `LMS_API_KEY` daksara kosong / salah / di-revoke | buat key baru (Langkah 1, Key B) |
| SSO: "Tautan masuk tidak valid atau kedaluwarsa" | secret beda, atau jam server selisih > 30 dtk | samakan secret, aktifkan NTP |
| SSO ke LMS ditolak "tidak bisa masuk lewat DAK" | email member = akun staf/admin LMS, atau user LMS disabled | pakai email lain; staf login dengan password |
| Order Kursus berisi `enroll_error` | `LMS_API_KEY` dak.co.id salah / scope kurang / LMS mati | perbaiki key → tombol **Ulangi enroll** |
| Akun member tidak muncul di LMS | `LMS_API_KEY` dak.co.id kosong/salah | perbaiki; dicoba ulang otomatis (maks. 1×/10 menit) atau saat member login SSO |
| Tombol beli kursus LMS masih ke Billing lama | `LMS_DAK_CHECKOUT_URL` kosong | isi env, restart LMS |
| Log daksara `WARNING: DAK_SSO_SECRET` | secret daksara kosong | isi `DAK_SSO_SECRET` |
