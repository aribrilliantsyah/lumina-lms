package shell_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/compat"
	"lms/internal/document"
)

func TestLoginAndUserInfo(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "s@x.com", "LMS Student")
	cl := env.Login(t, "s@x.com")
	var info map[string]any
	cl.Call(t, "lms.lms.api.get_user_info", nil, &info)
	require.Equal(t, "s@x.com", info["name"])
	require.Equal(t, true, info["is_student"])
	perms := info["permissions"].(map[string]any)["LMS Course"].(map[string]any)
	require.Equal(t, float64(0), perms["read"])
	require.Equal(t, float64(0), perms["create"])
}

func TestGuestCannotCallAuthMethods(t *testing.T) {
	env := apptest.New(t)
	g := env.Guest()
	r := g.Post("lms.lms.api.get_notifications", nil)
	require.Equal(t, 401, r.Status)
	g.Call(t, "lms.lms.api.get_lms_settings", nil, nil)
}

func TestCSRFRequired(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "s@x.com", "LMS Student")
	cl := env.Login(t, "s@x.com")
	cl.CSRF = "bad"
	r := cl.Post("lms.lms.api.get_notifications", nil)
	require.Equal(t, 400, r.Status)
	require.Equal(t, "CSRFTokenError", r.ExcType)
}

func TestUnportedMethodAnswers501(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "s@x.com", "LMS Student")
	cl := env.Login(t, "s@x.com")
	names := map[string]bool{}
	for _, n := range env.P.Methods.Names() {
		names[n] = true
	}
	for _, row := range compat.Inventory() {
		if !names[row.Method] {
			r := cl.Post(row.Method, nil)
			require.Equal(t, 501, r.Status, row.Method)
			return
		}
	}
}

func TestRegisteredMethodsAreInventoried(t *testing.T) {
	env := apptest.New(t)
	inv := map[string]bool{}
	for _, r := range compat.Inventory() {
		inv[r.Method] = true
	}
	for _, n := range env.P.Methods.Names() {
		require.True(t, inv[n], "method %s missing from inventory.tsv", n)
	}
}

func TestGuestSurfaceIsFrozen(t *testing.T) {
	env := apptest.New(t)
	allowed := map[string]bool{}
	for _, r := range compat.Inventory() {
		if r.Access == "guest" {
			allowed[r.Method] = true
		}
	}
	for _, n := range env.P.Methods.Guest() {
		require.True(t, allowed[n], "guest method %s not marked guest in inventory", n)
	}
}

func TestClientCRUDAndNotifications(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "m@x.com", "Moderator")
	env.User(t, "s@x.com", "LMS Student")
	mod := env.Login(t, "m@x.com")
	var cat map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Category", "category": "Go"}}, &cat)
	require.Equal(t, "Go", cat["name"])
	var list []map[string]any
	mod.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Category", "fields": []string{"name"}, "filters": map[string]any{"name": "Go"}}, &list)
	require.Len(t, list, 1)
	var n float64
	mod.Call(t, "frappe.client.get_count", map[string]any{"doctype": "LMS Category"}, &n)
	require.GreaterOrEqual(t, n, float64(1))

	st := env.Login(t, "s@x.com")
	st.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Category", "category": "X"}}, "PermissionError")

	env.Insert(t, document.Doc{"doctype": "Notification Log", "for_user": "s@x.com", "subject": "hi", "from_user": "m@x.com", "type": "Alert"})
	var notes []map[string]any
	st.Call(t, "lms.lms.api.get_notifications", nil, &notes)
	require.Len(t, notes, 1)
	require.Equal(t, "m", notes[0]["from_user_details"].(map[string]any)["full_name"])
	var cnt float64
	st.Call(t, "frappe.client.get_count", map[string]any{"doctype": "Notification Log", "filters": map[string]any{"for_user": "s@x.com", "read": 0}}, &cnt)
	require.Equal(t, float64(1), cnt)
	st.Call(t, "frappe.desk.doctype.notification_log.notification_log.mark_all_as_read", nil, nil)
	st.Call(t, "frappe.client.get_count", map[string]any{"doctype": "Notification Log", "filters": map[string]any{"for_user": "s@x.com", "read": 0}}, &cnt)
	require.Equal(t, float64(0), cnt)
}

func TestShellRendersBoot(t *testing.T) {
	env := apptest.New(t)
	resp, body := env.Guest().GetURL("/lms/courses")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), `window["site_name"] = "lms.test"`)
	require.True(t, strings.Contains(string(body), `window["csrf_token"] = ""`))
}

func TestSidebarAndUploads(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "m@x.com", "Moderator")
	mod := env.Login(t, "m@x.com")
	var sb map[string]any
	mod.Call(t, "lms.lms.api.get_sidebar_settings", nil, &sb)
	require.Len(t, sb["sidebar_rows"], 14)
	r := mod.Upload(t, "a.txt", []byte("hello"), map[string]string{"is_private": "1"})
	require.Equal(t, 200, r.Status, string(r.Body))
	var f map[string]any
	r.Decode(t, &f)
	url := f["file_url"].(string)
	require.True(t, strings.HasPrefix(url, "/private/files/"))
	resp, body := mod.GetURL(url)
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, "hello", string(body))
	resp, _ = env.Guest().GetURL(url)
	require.Equal(t, 403, resp.StatusCode)
}

func TestUserCanEditOwnProfile(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "s1@x.com", "LMS Student")
	env.User(t, "s2@x.com", "LMS Student")

	cl := env.Login(t, "s1@x.com")
	var updated map[string]any
	cl.Call(t, "frappe.client.set_value", map[string]any{
		"doctype": "User",
		"name":    "s1@x.com",
		"fieldname": map[string]any{
			"first_name": "Siti",
			"last_name":  "Aminah",
			"headline":   "Learner",
			"bio":        "<p>Halo</p>",
			"user_image": "/files/avatar.png",
			"open_to":    "Work",
			"linkedin":   "https://linkedin.com/in/siti",
			"github":     "https://github.com/siti",
			"twitter":    "https://twitter.com/siti",
		},
	}, &updated)
	require.Equal(t, "Siti", updated["first_name"])
	require.Equal(t, "Siti Aminah", updated["full_name"])
	require.Equal(t, "<p>Halo</p>", updated["bio"])

	// Cover image update via single-field set_value also works.
	cl.Call(t, "frappe.client.set_value", map[string]any{
		"doctype":   "User",
		"name":      "s1@x.com",
		"fieldname": "cover_image",
		"value":     "/files/cover.png",
	}, &updated)
	require.Equal(t, "/files/cover.png", updated["cover_image"])

	// Cannot edit another user's profile.
	cl.Fail(t, "frappe.client.set_value", map[string]any{
		"doctype":   "User",
		"name":      "s2@x.com",
		"fieldname": map[string]any{"first_name": "Hacked"},
	}, "PermissionError")
}
