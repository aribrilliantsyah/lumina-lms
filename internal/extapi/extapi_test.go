package extapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain/all"
	"lms/internal/extapi"
)

type apiResp struct {
	Status int
	Body   map[string]any
	Header http.Header
}

func call(t *testing.T, env *apptest.Env, method, path, key string, body any, hdr ...string) apiResp {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, env.Server.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out := apiResp{Status: resp.StatusCode, Header: resp.Header}
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &out.Body)
	return out
}

func errCode(r apiResp) string {
	if e, ok := r.Body["error"].(map[string]any); ok {
		return document.ToString(e["code"])
	}
	return ""
}

func newKey(t *testing.T, admin *apptest.Client, args map[string]any) (int64, string) {
	t.Helper()
	var out map[string]any
	admin.Call(t, "lms.api_keys.create", args, &out)
	secret := out["secret"].(string)
	require.True(t, strings.HasPrefix(secret, "lmk_"))
	return int64(out["id"].(float64)), secret
}

func outcomes(t *testing.T, env *apptest.Env) []string {
	rows, err := env.P.Pool.Query(env.Ctx, `SELECT outcome FROM api_request_log ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

func TestParticipantLifecycleThroughTheAPI(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	_, key := newKey(t, admin, map[string]any{"name": "HR system",
		"scopes": []string{extapi.ScopeParticipantsRead, extapi.ScopeParticipantsWrite, extapi.ScopeEnrollmentsWrite}})

	// The key is stored hashed, never in plain text.
	var stored string
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT key_hash FROM api_keys`).Scan(&stored))
	require.Equal(t, extapi.Hash(key), stored)
	require.NotContains(t, stored, key[4:])

	r := call(t, env, "POST", "/api/v1/participants", key, map[string]any{
		"email": "Budi@Example.com", "full_name": "Budi Santoso", "external_id": "HR-1042"})
	require.Equal(t, 201, r.Status, r.Body)
	p := r.Body["data"].(map[string]any)
	require.Equal(t, "budi@example.com", p["email"])
	require.Equal(t, "Budi", p["first_name"])
	require.Equal(t, "Santoso", p["last_name"])
	require.Equal(t, "HR-1042", p["external_id"])
	require.Equal(t, true, p["enabled"])

	r = call(t, env, "POST", "/api/v1/participants", key, map[string]any{"email": "budi@example.com", "full_name": "Again"})
	require.Equal(t, 409, r.Status)

	r = call(t, env, "POST", "/api/v1/participants", key, map[string]any{"email": "nope", "full_name": "X"})
	require.Equal(t, 422, r.Status)
	require.Equal(t, "validation_failed", errCode(r))

	r = call(t, env, "POST", "/api/v1/participants", key, map[string]any{"email": "a@b.co", "full_name": "X", "role": "System Manager"})
	require.Equal(t, 400, r.Status, "unknown fields such as role are rejected")

	// A course to enroll in.
	_, err := env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Course", "name": "go-basics", "title": "Go Basics",
		"short_introduction": "i", "description": "<p>d</p>", "published": 1})
	require.NoError(t, err)
	r = call(t, env, "POST", "/api/v1/participants/budi@example.com/enrollments", key, map[string]any{"course": "go-basics"})
	require.Equal(t, 201, r.Status, r.Body)
	r = call(t, env, "POST", "/api/v1/participants/budi@example.com/enrollments", key, map[string]any{"course": "go-basics"})
	require.Equal(t, 200, r.Status)
	require.Equal(t, true, r.Body["already_enrolled"])

	r = call(t, env, "GET", "/api/v1/participants/budi@example.com", key, nil)
	require.Equal(t, 200, r.Status)
	enr := r.Body["data"].(map[string]any)["enrollments"].([]any)
	require.Len(t, enr, 1)
	require.Equal(t, "go-basics", enr[0].(map[string]any)["id"])

	r = call(t, env, "GET", "/api/v1/participants?q=budi", key, nil)
	require.Equal(t, 200, r.Status)
	require.EqualValues(t, 1, r.Body["meta"].(map[string]any)["total"])

	r = call(t, env, "PATCH", "/api/v1/participants/budi@example.com", key, map[string]any{"full_name": "Budi S. Wibowo", "password": "s3cret-pass"})
	require.Equal(t, 200, r.Status, r.Body)
	require.Equal(t, "Budi", r.Body["data"].(map[string]any)["first_name"])
	require.Equal(t, "S. Wibowo", r.Body["data"].(map[string]any)["last_name"])

	r = call(t, env, "DELETE", "/api/v1/participants/budi@example.com/enrollments/course/go-basics", key, nil)
	require.Equal(t, 204, r.Status)

	r = call(t, env, "DELETE", "/api/v1/participants/budi@example.com", key, nil)
	require.Equal(t, 204, r.Status)
	r = call(t, env, "GET", "/api/v1/participants/budi@example.com", key, nil)
	require.Equal(t, false, r.Body["data"].(map[string]any)["enabled"])
	require.True(t, env.Exists("User", "budi@example.com"), "deactivate keeps the account")
}

func TestStaffAccountsAreOutOfReach(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	env.User(t, "mod@example.com", "Moderator")
	admin := env.Login(t, "Administrator")
	_, key := newKey(t, admin, map[string]any{"name": "x", "scopes": []string{extapi.ScopeParticipantsRead, extapi.ScopeParticipantsWrite}})
	for _, id := range []string{"mod@example.com", "Administrator", "Guest"} {
		r := call(t, env, "GET", "/api/v1/participants/"+id, key, nil)
		require.Equal(t, 404, r.Status, id)
		r = call(t, env, "PATCH", "/api/v1/participants/"+id, key, map[string]any{"password": "takeover123"})
		require.Equal(t, 404, r.Status, id)
	}
	r := call(t, env, "POST", "/api/v1/participants", key, map[string]any{"email": "mod@example.com", "full_name": "M"})
	require.Equal(t, 409, r.Status)
}

func TestKeyChecksAndLog(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	readID, readKey := newKey(t, admin, map[string]any{"name": "reader", "scopes": []string{extapi.ScopeParticipantsRead}})
	_, ipKey := newKey(t, admin, map[string]any{"name": "office only", "scopes": []string{extapi.ScopeParticipantsRead}, "allowed_ips": "10.9.0.0/16"})
	_, slowKey := newKey(t, admin, map[string]any{"name": "slow", "scopes": []string{extapi.ScopeParticipantsRead}, "rate_limit": 2})

	require.Equal(t, 401, call(t, env, "GET", "/api/v1/participants", "", nil).Status)
	require.Equal(t, 401, call(t, env, "GET", "/api/v1/participants", "lmk_wrongwrong_xxxxxxxx", nil).Status)
	r := call(t, env, "GET", "/api/v1/participants?api_key="+readKey, "", nil)
	require.Equal(t, 401, r.Status)
	require.Equal(t, "key_in_url", errCode(r))

	require.Equal(t, 200, call(t, env, "GET", "/api/v1/participants", readKey, nil).Status)
	r = call(t, env, "POST", "/api/v1/participants", readKey, map[string]any{"email": "a@b.co", "full_name": "A"})
	require.Equal(t, 403, r.Status)
	require.Equal(t, "insufficient_scope", errCode(r))

	// X-Forwarded-For is not trusted: the allowlist sees the real peer address.
	r = call(t, env, "GET", "/api/v1/participants", ipKey, nil, "X-Forwarded-For", "10.9.1.1")
	require.Equal(t, 403, r.Status)
	require.Equal(t, "ip_not_allowed", errCode(r))

	require.Equal(t, 200, call(t, env, "GET", "/api/v1/me", slowKey, nil).Status)
	require.Equal(t, 200, call(t, env, "GET", "/api/v1/me", slowKey, nil).Status)
	r = call(t, env, "GET", "/api/v1/me", slowKey, nil)
	require.Equal(t, 429, r.Status)
	require.NotEmpty(t, r.Header.Get("Retry-After"))

	admin.Call(t, "lms.api_keys.revoke", map[string]any{"id": readID, "reason": "leaked in a screenshot"}, nil)
	r = call(t, env, "GET", "/api/v1/participants", readKey, nil)
	require.Equal(t, 401, r.Status)
	require.Equal(t, "revoked_key", errCode(r))

	require.Equal(t, []string{"missing_key", "invalid_key", "invalid_key", "ok", "scope_denied", "ip_denied",
		"ok", "ok", "rate_limited", "revoked"}, outcomes(t, env))

	// The log never holds a full key, even one sent in a URL.
	var leaked int
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM api_request_log WHERE path LIKE '%'||$1||'%' OR key_prefix = $1`, readKey).Scan(&leaked))
	require.Zero(t, leaked)

	alerts, err := extapi.Alerts(env.Ctx, env.P)
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, a := range alerts {
		kinds[a.Kind] = true
	}
	require.True(t, kinds["revoked_key_in_use"], alerts)
	require.True(t, kinds["ip_denied"], alerts)
	require.True(t, kinds["key_in_url"], alerts)
	for _, a := range alerts {
		if a.Kind == "key_in_url" {
			require.NotNil(t, a.KeyID, "the exposed key is named so it can be rotated")
			require.Equal(t, readID, *a.KeyID)
		}
	}

	var logs map[string]any
	admin.Call(t, "lms.api_keys.logs", map[string]any{"outcome": "failed"}, &logs)
	require.EqualValues(t, 7, logs["total"])
	admin.Call(t, "lms.api_keys.logs", map[string]any{"q": "/me"}, &logs)
	require.EqualValues(t, 3, logs["total"])
	var keys map[string]any
	admin.Call(t, "lms.api_keys.list", nil, &keys)
	require.Len(t, keys["keys"], 3)
	require.NotContains(t, string(must(json.Marshal(keys))), readKey, "listing never returns a secret")
}

func TestRotateKeepsSettingsAndKillsOldKey(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	id, old := newKey(t, admin, map[string]any{"name": "lms sync", "scopes": []string{extapi.ScopeParticipantsRead}, "rate_limit": 30})
	var out map[string]any
	admin.Call(t, "lms.api_keys.rotate", map[string]any{"id": id}, &out)
	fresh := out["secret"].(string)
	require.NotEqual(t, old, fresh)
	require.Equal(t, 401, call(t, env, "GET", "/api/v1/me", old, nil).Status)
	r := call(t, env, "GET", "/api/v1/me", fresh, nil)
	require.Equal(t, 200, r.Status)
	require.Equal(t, "lms sync", r.Body["data"].(map[string]any)["name"])
	require.EqualValues(t, 30, r.Body["data"].(map[string]any)["rate_limit"])
}

func TestOnlySystemManagersManageKeys(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	mod := env.Login(t, env.User(t, "mod@example.com", "Moderator"))
	mod.Fail(t, "lms.api_keys.create", map[string]any{"name": "x", "scopes": []string{extapi.ScopeParticipantsRead}}, "PermissionError")
	mod.Fail(t, "lms.api_keys.logs", nil, "PermissionError")
	env.Guest().Fail(t, "lms.api_keys.list", nil, "AuthenticationError")
}

func TestSpecIsServedAndValidJSON(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	resp, body := env.Guest().GetURL("/api/v1/openapi.json")
	require.Equal(t, 200, resp.StatusCode)
	var spec map[string]any
	require.NoError(t, json.Unmarshal(body, &spec))
	require.Equal(t, "3.0.3", spec["openapi"])
	require.Contains(t, spec["paths"], "/participants/{id}/enrollments")
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestCoursesForAnotherWebsite(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	teacher := env.User(t, "guru@example.com", "Course Creator")
	admin := env.Login(t, "Administrator")
	_, key := newKey(t, admin, map[string]any{"name": "landing page", "scopes": []string{extapi.ScopeCoursesRead}})
	_, noCourses := newKey(t, admin, map[string]any{"name": "hr", "scopes": []string{extapi.ScopeParticipantsRead}})

	pub := env.Insert(t, document.Doc{"doctype": "LMS Course", "name": "go-dasar", "title": "Go Dasar",
		"short_introduction": "Belajar Go", "description": "<p>Isi lengkap</p>", "published": 1, "featured": 1,
		"tags": "go, backend", "image": "/files/go.png", "instructors": []any{map[string]any{"instructor": teacher}}})
	ch := env.Insert(t, document.Doc{"doctype": "Course Chapter", "course": pub.Name(), "title": "Pengenalan"})
	env.Insert(t, document.Doc{"doctype": "Chapter Reference", "parent": pub.Name(), "parenttype": "LMS Course",
		"parentfield": "chapters", "chapter": ch.Name()})
	ls1 := env.Insert(t, document.Doc{"doctype": "Course Lesson", "course": pub.Name(), "chapter": ch.Name(), "title": "Halo Go",
		"include_in_preview": 1, "body": "rahasia isi lesson"})
	env.Insert(t, document.Doc{"doctype": "Lesson Reference", "parent": ch.Name(), "parenttype": "Course Chapter",
		"parentfield": "lessons", "lesson": ls1.Name()})
	env.Insert(t, document.Doc{"doctype": "LMS Course", "name": "draft", "title": "Draft", "short_introduction": "x",
		"description": "<p>x</p>", "published": 0})

	require.Equal(t, 403, call(t, env, "GET", "/api/v1/courses", noCourses, nil).Status, "needs courses:read")
	require.Equal(t, 401, call(t, env, "GET", "/api/v1/courses", "", nil).Status)

	r := call(t, env, "GET", "/api/v1/courses", key, nil)
	require.Equal(t, 200, r.Status, r.Body)
	list := r.Body["data"].([]any)
	require.Len(t, list, 1, "drafts are never exposed")
	c := list[0].(map[string]any)
	require.Equal(t, "Go Dasar", c["title"])
	require.Equal(t, env.Server.URL+"/lms/courses/go-dasar", c["url"])
	require.Equal(t, env.Server.URL+"/files/go.png", c["image_url"])
	require.Equal(t, []any{"go", "backend"}, c["tags"])
	require.Equal(t, true, c["featured"])
	ins := c["instructors"].([]any)
	require.Len(t, ins, 1)
	require.NotContains(t, ins[0], "email", "instructor email is not published")

	require.EqualValues(t, 1, call(t, env, "GET", "/api/v1/courses?tag=backend", key, nil).Body["meta"].(map[string]any)["total"])
	require.EqualValues(t, 0, call(t, env, "GET", "/api/v1/courses?q=python", key, nil).Body["meta"].(map[string]any)["total"])

	r = call(t, env, "GET", "/api/v1/courses/go-dasar", key, nil)
	require.Equal(t, 200, r.Status, r.Body)
	d := r.Body["data"].(map[string]any)
	require.Equal(t, "<p>Isi lengkap</p>", d["description_html"])
	chs := d["chapters"].([]any)
	require.Len(t, chs, 1)
	ls := chs[0].(map[string]any)["lessons"].([]any)
	require.Len(t, ls, 1)
	require.Equal(t, "Halo Go", ls[0].(map[string]any)["title"])
	require.Equal(t, true, ls[0].(map[string]any)["preview"])
	require.NotContains(t, string(must(json.Marshal(d))), "rahasia", "lesson content stays in Lumina")

	require.Equal(t, 404, call(t, env, "GET", "/api/v1/courses/draft", key, nil).Status)
}

func TestBrowserKeysAreReadOnlyAndOriginBound(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	admin.Fail(t, "lms.api_keys.create", map[string]any{"name": "web", "scopes": []string{extapi.ScopeParticipantsRead},
		"allowed_origins": "https://www.example.com"}, "ValidationError")
	admin.Fail(t, "lms.api_keys.create", map[string]any{"name": "web", "scopes": []string{extapi.ScopeCoursesRead},
		"allowed_origins": "https://www.example.com/page"}, "ValidationError")
	webID, web := newKey(t, admin, map[string]any{"name": "landing", "scopes": []string{extapi.ScopeCoursesRead},
		"allowed_origins": "https://www.Example.com/"})
	_, server := newKey(t, admin, map[string]any{"name": "server", "scopes": []string{extapi.ScopeCoursesRead}})
	admin.Fail(t, "lms.api_keys.update", map[string]any{"id": webID, "scopes": []string{extapi.ScopeCoursesRead, extapi.ScopeParticipantsWrite}}, "ValidationError")

	// Preflight from a listed origin is answered; from others refused.
	r := call(t, env, "OPTIONS", "/api/v1/courses", "", nil, "Origin", "https://www.example.com", "Access-Control-Request-Method", "GET")
	require.Equal(t, 204, r.Status)
	require.Equal(t, "https://www.example.com", r.Header.Get("Access-Control-Allow-Origin"))
	r = call(t, env, "OPTIONS", "/api/v1/courses", "", nil, "Origin", "https://evil.example", "Access-Control-Request-Method", "GET")
	require.Equal(t, 403, r.Status)

	r = call(t, env, "GET", "/api/v1/courses", web, nil, "Origin", "https://www.example.com")
	require.Equal(t, 200, r.Status, r.Body)
	require.Equal(t, "https://www.example.com", r.Header.Get("Access-Control-Allow-Origin"))
	r = call(t, env, "GET", "/api/v1/courses", web, nil, "Origin", "https://evil.example")
	require.Equal(t, 403, r.Status)
	require.Equal(t, "origin_not_allowed", errCode(r))
	// A server key turning up in a web page is refused too.
	r = call(t, env, "GET", "/api/v1/courses", server, nil, "Origin", "https://www.example.com")
	require.Equal(t, 403, r.Status)
	require.Equal(t, 200, call(t, env, "GET", "/api/v1/courses", server, nil).Status)

	alerts, err := extapi.Alerts(env.Ctx, env.P)
	require.NoError(t, err)
	found := false
	for _, a := range alerts {
		found = found || a.Kind == "origin_denied"
	}
	require.True(t, found, alerts)
}

func TestParticipantIDMayBePercentEncoded(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	_, key := newKey(t, admin, map[string]any{"name": "DAK",
		"scopes": []string{extapi.ScopeParticipantsRead, extapi.ScopeParticipantsWrite, extapi.ScopeEnrollmentsWrite}})
	r := call(t, env, "POST", "/api/v1/participants", key, map[string]any{"email": "budi@example.com", "full_name": "Budi Santoso"})
	require.Equal(t, 201, r.Status, r.Body)
	_, err := env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Course", "name": "go-basics", "title": "Go Basics",
		"short_introduction": "i", "description": "<p>d</p>", "published": 1})
	require.NoError(t, err)
	r = call(t, env, "POST", "/api/v1/participants/budi%40example.com/enrollments", key, map[string]any{"course": "go-basics"})
	require.Equal(t, 201, r.Status, r.Body)
	r = call(t, env, "GET", "/api/v1/participants/budi%40example.com", key, nil)
	require.Equal(t, 200, r.Status, r.Body)
}

func TestQRISPaymentHookAcceptsCamelCasePayload(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	_, key := newKey(t, admin, map[string]any{"name": "Payment Listener",
		"scopes": []string{extapi.ScopeEnrollmentsWrite}})

	learner := env.User(t, "qris-hook@example.com", "LMS Student")
	_, err := env.P.Model.Insert(env.Ctx, document.Doc{
		"doctype": "LMS Course", "name": "qris-course", "title": "QRIS Course",
		"short_introduction": "i", "description": "<p>d</p>", "published": 1,
		"paid_course": 1, "course_price": 1000, "currency": "IDR",
	})
	require.NoError(t, err)

	cl := env.Login(t, learner)
	var checkout map[string]any
	cl.Call(t, "lms.lms.qris.get_checkout", map[string]any{"course": "qris-course"}, &checkout)
	order := checkout["order"].(map[string]any)
	amount := int64(order["amount"].(float64))

	r := call(t, env, "POST", "/api/v1/payments/qris/status", key, map[string]any{
		"amount":            amount,
		"status":            "paid",
		"merchantReference": "notif-com.android.shell-115",
		"paidAt":            "2026-12-08T10:11:27.563+07:00",
		"note":              "Auto paid dari notifikasi merchant",
		"rawPayload": map[string]any{
			"source":      "android-notification-reader",
			"packageName": "com.android.shell",
		},
	})
	require.Equal(t, 200, r.Status, r.Body)
	data := r.Body["data"].(map[string]any)
	require.Equal(t, "paid", data["status"])
	require.Equal(t, "notif-com.android.shell-115", data["merchant_reference"])
}
