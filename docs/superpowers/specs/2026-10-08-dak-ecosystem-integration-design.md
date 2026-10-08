# Integrasi Ekosistem DAK (dak.co.id · daksara.com · Lumina LMS) — Design

Status: draft untuk review. File ini identik di ketiga repo:
- `revampwebdak/docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`
- `daksara/docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`
- `lumina-go/docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md`

## 1. Tujuan

Tiga aplikasi terhubung dengan dak.co.id sebagai pusat:

| Aplikasi | Repo | Peran |
|---|---|---|
| dak.co.id | `NodeJS/revampwebdak` (AdonisJS 6, Postgres) | Sumber akun member, data webinar, semua pembayaran (QRIS/manual + payment hook), SSO issuer |
| daksara.com | `Go/daksara` (Echo v4, templ, HTMX, SQLite) | Website marketing: menampilkan webinar (dari DAK) dan pelatihan (dari LMS); pendaftaran + bayar webinar dengan QRIS DAK |
| Lumina LMS | `Go/lumina-go` (Echo v5, Postgres, Vue) | Kursus; login peserta via akun DAK; kursus berbayar dibayar di DAK |

Kriteria sukses:
1. Halaman `/webinar` daksara menampilkan event DAK asli (bukan mock), via API ber-Basic-Auth.
2. Halaman `/pelatihan` daksara menampilkan kursus LMS asli via API key LMS.
3. Member DAK login ke LMS dengan tombol "Masuk dengan akun DAK" — satu password (di DAK).
4. Member DAK yang terverifikasi otomatis punya akun LMS.
5. Kursus berbayar: peserta bayar di DAK (QRIS/manual, kode unik); setelah status `paid` (hook atau verifikasi admin) peserta otomatis ter-enroll di LMS. Sebelum bayar, materi terkunci (perilaku LMS saat ini).
6. Webinar berbayar bisa didaftarkan dan dibayar dari daksara (QRIS dari DAK ditampilkan di daksara); wajib member DAK.
7. Signup mandiri di LMS bisa dimatikan lewat env; deployment DAK mematikannya. Login password LMS tetap untuk staf.

## 2. Keputusan

| # | Keputusan | Alasan |
|---|---|---|
| D1 | DAK satu-satunya pemegang password peserta. LMS & daksara pakai SSO token sekali pakai dari DAK. | Satu password; verifikasi email & Google login DAK otomatis berlaku. |
| D2 | SSO = token HMAC-SHA256 di query string, TTL 60 detik, nonce sekali pakai, secret terpisah per audience (`lms`, `daksara`). | Sederhana, tanpa library OIDC; secret bocor di satu app tidak membuka app lain. |
| D3 | Partner API DAK untuk daksara: `/api/v1/partner/*`, HTTP Basic Auth (username:password per klien), dikelola di dashboard DAK. | Permintaan user (username:password). Password di-hash, ditampilkan sekali. |
| D4 | Pembayaran kursus = tabel baru `course_orders` di DAK (bukan `event_payments`). Payment hook yang sudah ada diperluas untuk mencari di kedua tabel. | `event_payments.registration_id` wajib; kursus tidak punya registrasi event. |
| D5 | Kode unik kursus dipilih sehingga `amount` tidak bentrok dengan tagihan `pending` mana pun (event atau kursus). | Hook bisa mencocokkan hanya dengan nominal. |
| D6 | DAK enroll ke LMS via API LMS yang sudah ada (`POST /api/v1/participants/:id/enrollments`, aktor System → lolos cek `paid_course`). | Tidak perlu endpoint LMS baru. |
| D7 | Akun LMS dibuat oleh DAK saat member pertama kali lolos auth dalam keadaan terverifikasi (kolom `participants.lms_provisioned_at`), dan juga oleh LMS saat SSO jika belum ada. | Menangkap semua jalur (register, Google, member lama) tanpa backfill. |
| D8 | Signup LMS: env `LMS_SIGNUP_DISABLED=1` memaksa mati, mengalahkan setting `disable_signup`. Default kode `0` (Lumina tetap generik); `.env.example` DAK set `1`. | Permintaan user. |
| D9 | SSO ke akun staf LMS (role System Manager/Moderator/Course Creator/Batch Evaluator, atau Administrator/System User) ditolak. | Member DAK dengan email sama tidak boleh mendapat sesi staf. |
| D10 | Daksara tidak menyimpan data registrasi/pembayaran; semua status dibaca dari DAK. Upload bukti bayar dilakukan di DAK (link dari daksara). | YAGNI; satu sumber kebenaran. |
| D11 | Tombol "Daftar" pelatihan di daksara: kursus berbayar → `{DAK_URL}/kursus/{id}/beli`; gratis → URL kursus LMS. | Langsung ke tempat bayar. |

## 3. Kontrak bersama

### 3.1 SSO token (DAK → LMS, DAK → daksara)

```
token   = B64URL(payload_json) + "." + B64URL(HMAC_SHA256(secret, B64URL(payload_json)))
B64URL  = base64url tanpa padding "="
payload = {"v":1,"aud":"lms"|"daksara","sub":"<participant uuid>","email":"<lowercase>","name":"<full name>","iat":<unix>,"exp":<iat+60>,"nonce":"<32 hex>"}
```

Penerbit (DAK) — `GET /sso/:audience?return=<path>`:
- `audience` ∈ {`lms`, `daksara`} dan audience tsb terkonfigurasi; selain itu 404.
- Dilindungi `participantAuth` (login + email terverifikasi). Bila belum login, URL `/sso/...` disimpan sebagai intended URL dan dipakai setelah login/verifikasi.
- `return` dinormalisasi: harus diawali `/`, tidak diawali `//`, tidak mengandung `\`, tidak mengandung karakter kontrol (byte < 0x20 atau 0x7f — browser membuang tab/CR/LF sehingga `/\t/evil.com` menjadi `//evil.com`), dan bila di-parse sebagai URL tidak punya scheme maupun host; selain itu jadi `/` (atau fallback penerima).
- Redirect 302 ke `{SSO_<AUD>_CALLBACK_URL}?token=<token>&return=<urlencoded return>`.

Penerima (LMS `GET /sso/dak`, daksara `GET /sso/dak`) menolak (HTTP 400, halaman pesan singkat, tanpa membocorkan alasan detail ke user) bila:
1. format bukan dua segmen base64url, atau JSON tidak valid;
2. signature tidak cocok (bandingkan constant-time);
3. `v != 1` atau `aud` bukan milik penerima;
4. `exp < now` atau `iat > now + 30`;
5. `email` kosong;
6. `nonce` sudah pernah dipakai (simpan nonce sampai `exp + 60` detik, lalu boleh dihapus).

`return` di penerima dinormalisasi dengan aturan yang sama dengan penerbit.

Test vector (semua implementasi wajib lolos):
```
secret  = test-secret
payload = {"v":1,"aud":"lms","sub":"00000000-0000-4000-8000-000000000001","email":"budi@example.com","name":"Budi Santoso","iat":1791400000,"exp":1791400060,"nonce":"0123456789abcdef0123456789abcdef"}
token   = eyJ2IjoxLCJhdWQiOiJsbXMiLCJzdWIiOiIwMDAwMDAwMC0wMDAwLTQwMDAtODAwMC0wMDAwMDAwMDAwMDEiLCJlbWFpbCI6ImJ1ZGlAZXhhbXBsZS5jb20iLCJuYW1lIjoiQnVkaSBTYW50b3NvIiwiaWF0IjoxNzkxNDAwMDAwLCJleHAiOjE3OTE0MDAwNjAsIm5vbmNlIjoiMDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWYifQ.Nb4FJ4Xqyg085UVLXkmgxsNch-4y2yIfMEZ94Zm3B6s
```
Penanda tangan DAK harus menghasilkan token persis di atas untuk payload string tsb; verifier Go harus menerimanya saat `now = 1791400010` dan menolaknya saat `now = 1791400061`.

### 3.2 Partner API DAK (dipakai daksara)

Base: `{DAK_URL}/api/v1/partner`. Auth: `Authorization: Basic base64(username:password)`. Semua respon JSON. CSRF tidak berlaku.

Error: `{"error":{"code":"<code>","message":"<teks>"}}`

| HTTP | code |
|---|---|
| 401 | `unauthorized` (header salah/klien nonaktif) |
| 403 | `forbidden` (scope kurang) |
| 404 | `not_found`, `member_not_found` |
| 409 | `member_unverified`, `registration_closed`, `sold_out` |
| 422 | `validation_failed` |

Scope: `webinars:read`, `registrations:write`.

`Webinar` object:
```json
{
  "id": "uuid", "slug": "string", "title": "string", "summary": "string|null",
  "banner_url": "absolute url|null", "format": "online|offline|hybrid",
  "starts_at": "ISO8601", "ends_at": "ISO8601", "timezone": "Asia/Jakarta",
  "status": "upcoming|finished",
  "is_free": true, "price": 0,
  "quota": 100, "quota_left": 43,
  "speakers": [{"name":"", "title":"|null", "company":"|null", "avatar_url":"|null"}],
  "url": "{DAK_URL}/acara/{slug}"
}
```
- Waktu (`starts_at`, `ends_at`, `expires_at`) dikirim ISO8601 dengan offset zona `timezone` event (mis. `+07:00`); konsumen tetap wajib mengonversi ke zona tampilannya sendiri (daksara: Asia/Jakarta).
- `quota_left` = 0 bila tidak ada tiket tersedia (sold out), walaupun `quota` null.
- `price` = harga tiket aktif termurah (integer Rupiah); `is_free` = `price == 0`.
- `quota` = `events.capacity` (null = tak terbatas); `quota_left` = dari `ticketAvailability` (null = tak terbatas).
- `upcoming`: status ∈ {published, registration_closed, ongoing} dan `ends_at >= now`. `finished`: status `completed`, atau status ∈ upcoming-set dan `ends_at < now`. Draft, cancelled, soft-deleted tidak pernah tampil.

Endpoint:

| Method | Path | Scope | Hasil |
|---|---|---|---|
| GET | `/webinars?status=upcoming\|finished&format=&page=1&per_page=12` | webinars:read | `{"data":[Webinar],"meta":{"page","per_page","total"}}`; `per_page` maks 50; upcoming diurut `starts_at` naik, finished turun |
| GET | `/webinars/:slug` | webinars:read | `{"data": Webinar + {"description_html": "string\|null"}}` |
| POST | `/webinars/:slug/registrations` body `{"email":"..."}` | registrations:write | 201 `{"data":Registration}` baru; 200 bila member sudah terdaftar (registrasi yang ada) |
| GET | `/registrations/:id?email=...` | registrations:write | `{"data":Registration}`; 404 `not_found` bila id tidak ada atau email bukan pemiliknya |

Member untuk POST: participant dengan email itu, `is_active`, tidak terhapus → jika tidak ada `member_not_found`; jika `email_verified_at` null → `member_unverified`. Tiket yang dipakai = `ticketAvailability(event).ticket`.

`Registration` object:
```json
{
  "id": "uuid", "status": "pending_payment|confirmed|attended|cancelled",
  "payment_status": "pending|paid|failed|expired|refunded|rejected",
  "webinar": {"slug":"", "title":"", "starts_at":"ISO8601"},
  "payment": null | {
    "order_id":"EVENT-...", "amount": 150123, "base_amount": 150000, "unique_code": 123,
    "status":"pending|paid|...", "expires_at":"ISO8601|null",
    "pay_url":"{DAK_URL}/peserta/pembayaran/{registration id}"
  },
  "payment_methods": [{"id":"uuid","type":"qris|bank|ewallet","name":"","provider":"|null",
    "account_number":"|null","account_name":"|null","instructions":"|null",
    "qr_image_url":"absolute|null","logo_url":"absolute|null"}]
}
```
`payment_methods` = metode aktif (`is_active`, tidak terhapus, urut `sort_order`); kosong bila `payment` null.

### 3.3 API LMS yang dipakai (sudah ada, tidak diubah)

- `GET /api/v1/courses`, `GET /api/v1/courses/:id` (scope `courses:read`) — dipakai daksara dan DAK.
- `POST /api/v1/participants` `{"email","full_name","external_id"}` (scope `participants:write`) — 201 dibuat, 409 `already_exists` dianggap sukses.
- `POST /api/v1/participants/:email/enrollments` (email dikirim apa adanya di path: `@` dan `+` TIDAK di-percent-encode; LMS juga meng-unescape parameter ini) `{"course":"<id>"}` (scope `enrollments:write`) — 201 / 200 `already_enrolled` dianggap sukses.
Auth: `Authorization: Bearer lmk_...`.

### 3.4 Alur pembelian kursus

1. LMS (kursus `paid_course`): tombol beli → `{LMS_DAK_CHECKOUT_URL}/{course id}/beli` = `{DAK_URL}/kursus/{id}/beli`. Daksara memakai URL yang sama.
2. DAK `GET /kursus/:courseId/beli` (participantAuth):
   - ambil kursus dari LMS (`GET /api/v1/courses/:id`); 404 → halaman "kursus tidak ditemukan";
   - kursus gratis (`paid=false`) → redirect `/sso/lms?return=/lms/courses/{id}`;
   - order `paid` milik peserta untuk kursus ini sudah ada → redirect yang sama;
   - order `pending` belum kedaluwarsa → pakai ulang; selain itu buat order baru (harga dari LMS, `expires_at = now + 1 hari`);
   - redirect `/peserta/kursus/{order id}`.
3. Halaman bayar menampilkan nominal (`amount` = `base_amount + unique_code`), metode (QRIS image, rekening), form upload bukti.
4. Status `paid` via hook (`POST /api/v1/event-payments/status`, `POST` webhook lama) atau admin (`/dashboard/course-orders`) → `CourseOrderService.markPaid` → `LmsClient.enroll`; sukses → `enrolled_at`; gagal → `enroll_error` disimpan, admin bisa "Ulangi enroll".
5. Dashboard peserta menampilkan order kursus dan tombol "Buka kursus" → `/sso/lms?return=/lms/courses/{id}`.

Hook: `orderId` diawali `COURSE-` → `course_orders`; `EVENT-` → `event_payments`; hanya `amount` → cari `pending` dengan amount itu di kedua tabel; 0 → "Pembayaran tidak ditemukan.", >1 → "Nominal pembayaran ambigu." (pesan yang sudah ada).

### 3.5 Alur webinar dari daksara

1. Kartu webinar daksara: tombol "Daftar" → `/webinar/{slug}/daftar`.
2. Belum login member → `/masuk?return=/webinar/{slug}/daftar` → DAK `/sso/daksara?return=...` → daksara `/sso/dak` → sesi member (`email`, `name`) → kembali.
3. `GET /webinar/{slug}/daftar`: ringkasan webinar + harga + tombol konfirmasi (form POST, CSRF).
4. `POST`: daksara panggil `POST /webinars/{slug}/registrations`; redirect `/webinar/registrasi/{id}`.
5. `GET /webinar/registrasi/{id}`: tampilkan status; bila `pending_payment`: nominal, QRIS image + metode lain, batas waktu, link "Upload bukti di dak.co.id" (`pay_url`). Bagian status di-poll HTMX tiap 10 detik (`GET /webinar/registrasi/{id}/status`). Bila `confirmed`: pesan sukses + link dashboard DAK.
6. `member_not_found` tidak mungkin terjadi lewat SSO kecuali akun dihapus; tampilkan pesan + link daftar DAK.

## 4. Konfigurasi (env)

dak.co.id:
```
SSO_LMS_CALLBACK_URL=https://lms.dak.co.id/sso/dak
SSO_LMS_SECRET=<32+ byte random>
SSO_DAKSARA_CALLBACK_URL=https://daksara.com/sso/dak
SSO_DAKSARA_SECRET=<32+ byte random>
LMS_URL=https://lms.dak.co.id
LMS_API_URL=https://lms.dak.co.id/api/v1
LMS_API_KEY=lmk_...            # scopes: courses:read, participants:write, enrollments:write
```
Semua opsional di `start/env.ts`; fitur terkait nonaktif (404 / no-op) bila kosong.

LMS:
```
LMS_SIGNUP_DISABLED=1
LMS_DAK_SSO_URL=https://dak.co.id/sso/lms
LMS_DAK_SSO_SECRET=<sama dengan SSO_LMS_SECRET>
LMS_DAK_CHECKOUT_URL=https://dak.co.id/kursus
```

daksara (menggantikan `LMS_BASE_URL` dan `WEBINAR_BASE_URL`):
```
DAK_URL=https://dak.co.id
DAK_API_USERNAME=daksara
DAK_API_PASSWORD=<dari dashboard DAK>
DAK_SSO_SECRET=<sama dengan SSO_DAKSARA_SECRET>
DAK_WEBINAR_FORMAT=            # kosong = semua format; mis. "online"
LMS_URL=https://lms.dak.co.id
LMS_API_KEY=lmk_...            # scope: courses:read
```
Bila `DAK_API_USERNAME`/`LMS_API_KEY` kosong, daksara tetap memakai mock service (mode dev).

## 5. Penanganan error

- Daksara: kegagalan API DAK/LMS → log + daftar kosong (empty state yang sudah ada); hasil sukses di-cache 5 menit (cache yang ada). Timeout HTTP client 8 detik.
- DAK → LMS: provisioning gagal tidak memblokir login (log warning, `lms_provisioned_at` tetap null sehingga dicoba lagi pada login berikutnya). Enroll gagal disimpan di `course_orders.enroll_error`.
- SSO gagal → halaman 400 dengan link "Coba lagi" ke start URL.

## 6. Pengujian

- Unit: sign/verify SSO (test vector, kedaluwarsa, signature salah, aud salah, nonce ulang, return berbahaya) di ketiga repo.
- DAK functional (Japa): partner API (auth, scope, list/detail, register idempotent, member_unverified), checkout kursus dengan LMS di-fake, hook course order, provisioning.
- LMS (go test + apptest): `/sso/dak` membuat user baru, login user lama, tolak staf/disabled, signup env.
- daksara (go test + httptest): klien DAK & LMS terhadap server stub dengan JSON contoh dari spec ini, handler registrasi.
- Integrasi manual (setelah ketiga plan selesai): checklist di bagian 7.

## 7. Checklist integrasi akhir (manual, staging)

1. Buat API client "daksara" di dashboard DAK (scope webinars:read, registrations:write); isi env daksara.
2. Buat API key LMS untuk DAK (courses:read, participants:write, enrollments:write) dan untuk daksara (courses:read).
3. Samakan secret SSO di DAK/LMS/daksara.
4. Daftar member baru di DAK → verifikasi email → cek user muncul di LMS.
5. LMS → "Masuk dengan akun DAK" → masuk sebagai member.
6. Kursus berbayar → bayar → tandai paid lewat `POST /api/v1/event-payments/status` → peserta ter-enroll dan bisa membuka lesson.
7. daksara `/webinar` → daftar webinar berbayar → QRIS tampil → tandai paid di DAK → status di daksara berubah jadi terkonfirmasi.
