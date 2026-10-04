# Participant API

The participant API lets another platform manage learners in Lumina. An HR system, a school portal or a shop can create accounts, keep names and status in sync, and enroll people in courses and batches, with no one copying data by hand.

The full machine-readable specification (OpenAPI 3) is served by your site at `/api/v1/openapi.json`. Paste that URL into Postman, Insomnia or any OpenAPI tool to get every endpoint ready to try.

## Create an API key

1. Open **Settings → API → API Keys** (you need the System Manager role).
2. Click **New key** and give it a name that says who will use it, such as "HR system".
3. Tick only the permissions that platform needs:
   - **Read participants** (`participants:read`): list participants and see their enrollments.
   - **Manage participants** (`participants:write`): create, update and deactivate accounts.
   - **Manage enrollments** (`enrollments:write`): enroll in courses and batches, or remove an enrollment.
4. Optional but recommended:
   - **Allowed IP addresses**: the servers of the other platform, one IP or CIDR range per line (for example `203.0.113.10` or `10.0.0.0/16`). A copy of the key used from anywhere else is refused.
   - **Rate limit**: requests per minute. Calls above it get `429 Too Many Requests`.
   - **Expires on**: the key stops working after this date.
5. Click **Create key** and copy the key from the dialog.

The key is shown **once**. Lumina stores only a fingerprint (a SHA-256 hash), so nobody, including administrators, can read it again. If it is lost, rotate the key to get a new one.

## Call the API

Send the key in the `Authorization` header on every request:

```
curl https://lms.example.com/api/v1/participants \
  -H "Authorization: Bearer lmk_xxxxxxxx_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
```

`X-API-Key: <key>` works too. Never put the key in the URL: such requests are refused, logged and raised as an alert, because URLs end up in proxy, server and browser logs.

### Endpoints

| Method and path | Permission | What it does |
| --- | --- | --- |
| `GET /api/v1/me` | any | Name, permissions, rate limit and expiry of the calling key |
| `GET /api/v1/participants` | participants:read | List participants. Query: `q` (search email, name, username), `enabled`, `page`, `per_page` (max 100) |
| `GET /api/v1/participants/{id}` | participants:read | One participant with their enrollments |
| `POST /api/v1/participants` | participants:write | Create a participant |
| `PATCH /api/v1/participants/{id}` | participants:write | Change name, username, password, enabled, external id |
| `DELETE /api/v1/participants/{id}` | participants:write | Deactivate (sign out, keep history and certificates) |
| `POST /api/v1/participants/{id}/enrollments` | enrollments:write | Enroll: `{"course": "<id>"}` or `{"batch": "<id>"}` |
| `DELETE /api/v1/participants/{id}/enrollments/{course\|batch}/{id}` | enrollments:write | Remove an enrollment |

`{id}` can be the participant's email, username or user id.

### Create a participant

```
curl -X POST https://lms.example.com/api/v1/participants \
  -H "Authorization: Bearer $LUMINA_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"email": "budi@example.com", "full_name": "Budi Santoso", "external_id": "HR-1042", "send_invite": true}'
```

- `email` is required, and `full_name` or `first_name`.
- `external_id` is your platform's own id for the person. It is returned on every read, so you can match records.
- Either send a `password` (8 characters or more) or set `send_invite: true` to email a link where the person chooses their own password. The invite needs outgoing email to be configured; the response says whether it was sent (`invite_sent`).
- Unknown fields are refused. You cannot give anyone a role through the API.

The response is `201 Created` with the participant. If the email already exists you get `409 Conflict` with the existing id.

### Enroll in a course

```
curl -X POST https://lms.example.com/api/v1/participants/budi@example.com/enrollments \
  -H "Authorization: Bearer $LUMINA_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"course": "intro-to-python"}'
```

The course id is the last part of the course URL (`/lms/courses/intro-to-python`). Enrolling twice is harmless: the second call returns `200` with `"already_enrolled": true`.

### Errors

Every error has the same shape:

```
{"error": {"code": "validation_failed", "message": "A valid email is required.", "field": "email"}}
```

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `invalid_body` | The body is not JSON or has fields that are not documented |
| 401 | `missing_key`, `invalid_key`, `revoked_key`, `expired_key`, `key_in_url` | The key is missing, wrong, revoked, expired, or was sent in the URL |
| 403 | `insufficient_scope` | The key lacks the permission for this endpoint |
| 403 | `ip_not_allowed` | The request came from an IP outside the key's allowlist |
| 404 | `not_found` | No such participant, or the participant is a staff account |
| 409 | `already_exists` | The email is already in use |
| 422 | `validation_failed`, `rejected` | A field is invalid, or Lumina refused the change |
| 429 | `rate_limited` | Too many requests; wait for the seconds in `Retry-After` |

## What the API cannot touch

Only learner accounts are reachable. Accounts with the System Manager, Moderator, Course Creator or Evaluator role are never listed, read or changed, so a leaked key cannot be used to take over an administrator. Deleting through the API only deactivates an account; progress, submissions and certificates stay.

## Watch the API Logs

**Settings → API → API Logs** lists every incoming call, accepted or refused: time, method and path, result, key, IP address, user agent and duration. Filter by result, key or IP, and click a row for details. Logs are kept for 90 days. A full key is never written to the log: only its first characters (`lmk_xxxxxxxx`), and any key-looking value in a URL is replaced with `[redacted]`.

At the top of the page Lumina raises alerts for signs that a key has leaked or is being guessed, looking back 24 hours:

- **Revoked or expired key still in use**: someone still has the old key.
- **IP outside the allowlist**: the key is being used from a server that is not yours.
- **Many IP addresses**: one key used from four or more addresses.
- **Wrong keys from one IP**: 20 or more failed attempts, which looks like guessing.
- **Key sent in a URL**: the key may now sit in logs elsewhere.

## If a key leaks

1. Open **Settings → API → API Keys**, open the key's menu and choose **Rotate**. A new key with the same permissions is created and the old one stops working at once.
2. Put the new key in the other platform.
3. Check **API Logs** for calls made with the old key, and from which IP addresses.

Choose **Revoke** instead when the platform no longer needs access at all.

## Good practice

- One key per platform, so you can revoke one without breaking the others.
- Give each key only the permissions it needs.
- Restrict keys to the other platform's server IPs whenever you can.
- Keep keys in the other platform's secret store or environment variables, never in source code, chat or tickets.
- Set an expiry date and rotate keys regularly.
