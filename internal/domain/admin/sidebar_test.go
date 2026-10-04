package admin_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/admin"
)

func newEnv(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "admin", Register: admin.Register, Mount: admin.Mount})
}

func sidebarRows(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	var rows []map[string]any
	for _, r := range out["sidebar_rows"].([]any) {
		rows = append(rows, r.(map[string]any))
	}
	return rows
}

func TestSidebarItems(t *testing.T) {
	env := newEnv(t)
	env.User(t, "m@x.com", "Moderator")
	env.User(t, "s@x.com", "LMS Student")
	hb := env.Insert(t, document.Doc{"doctype": "Web Page", "title": "Handbook", "route": "handbook", "published": 1}).Name()
	draft := env.Insert(t, document.Doc{"doctype": "Web Page", "title": "Draft", "route": "draft", "published": 0}).Name()

	st := env.Login(t, "s@x.com")
	st.Fail(t, "lms.lms.api.update_sidebar_item", map[string]any{"webpage": hb, "icon": "book"}, "PermissionError")
	st.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": []any{}}, "PermissionError")
	st.Fail(t, "lms.lms.api.delete_sidebar_item", map[string]any{"webpage": hb}, "PermissionError")

	mod := env.Login(t, "m@x.com")
	mod.Fail(t, "lms.lms.api.update_sidebar_item", map[string]any{"webpage": draft, "icon": "book"}, "ValidationError")
	// Icon is mandatory for non built-in rows.
	mod.Fail(t, "lms.lms.api.update_sidebar_item", map[string]any{"webpage": hb}, "ValidationError")

	var out map[string]any
	mod.Call(t, "lms.lms.api.update_sidebar_item", map[string]any{"webpage": hb, "icon": "book"}, &out)
	rows := sidebarRows(t, out)
	require.Len(t, rows, 15)
	last := rows[14]
	require.Equal(t, strings.ToLower(hb), last["name1"])
	require.Equal(t, hb, last["web_page"])
	require.Equal(t, "Handbook", last["label"])
	require.Equal(t, "handbook", last["to"])
	require.Len(t, out["web_pages"], 1)

	// Re-icon keeps a single row.
	mod.Call(t, "lms.lms.api.update_sidebar_item", map[string]any{"webpage": hb, "icon": "star"}, &out)
	rows = sidebarRows(t, out)
	require.Len(t, rows, 15)
	require.Equal(t, "star", rows[14]["icon"])

	// Reorder + hide via save_sidebar_items.
	payload := []any{}
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		row := map[string]any{"name1": r["name1"], "is_standard": r["is_standard"], "item_type": r["item_type"],
			"hidden": r["hidden"], "web_page": r["web_page"], "icon": r["icon"]}
		if r["name1"] == "courses" {
			row["hidden"] = 1
		}
		payload = append(payload, row)
	}
	mod.Call(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": payload}, &out)
	rows = sidebarRows(t, out)
	require.Equal(t, hb, rows[0]["web_page"])
	require.Equal(t, float64(0), out["courses"])

	// Deleting a standard row is refused; hiding home is refused.
	mod.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": payload[:3]}, "ValidationError")
	bad := append([]any{}, payload...)
	for i, r := range bad {
		m := r.(map[string]any)
		if m["name1"] == "home" {
			cp := map[string]any{}
			for k, v := range m {
				cp[k] = v
			}
			cp["hidden"] = 1
			bad[i] = cp
		}
	}
	mod.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": bad}, "ValidationError")
	route := append(append([]any{}, payload...), map[string]any{"item_type": "Route", "route": "//evil.com", "icon": "x", "title": "Evil"})
	mod.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": route}, "ValidationError")
	ext := append(append([]any{}, payload...), map[string]any{"item_type": "External", "url": "javascript:alert(1)", "icon": "x", "title": "X"})
	mod.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": ext}, "ValidationError")
	mod.Fail(t, "lms.lms.api.save_sidebar_items", map[string]any{"rows": "nope"}, "ValidationError")

	mod.Call(t, "lms.lms.api.delete_sidebar_item", map[string]any{"webpage": hb}, nil)
	mod.Call(t, "lms.lms.api.get_sidebar_settings", nil, &out)
	require.Len(t, sidebarRows(t, out), 14)
}

func TestLMSSettingsValidate(t *testing.T) {
	env := newEnv(t)
	adm := env.Login(t, "Administrator")
	up := func(values map[string]any) map[string]any {
		return map[string]any{"doctype": "LMS Settings", "name": "LMS Settings", "fieldname": values}
	}
	adm.Fail(t, "frappe.client.set_value", up(map[string]any{"lesson_dwell_time": 0}), "ValidationError")
	adm.Fail(t, "frappe.client.set_value", up(map[string]any{"contact_us_email": "nope"}), "ValidationError")
	adm.Fail(t, "frappe.client.set_value", up(map[string]any{"contact_us_url": "ftp://x"}), "ValidationError")
	adm.Fail(t, "frappe.client.set_value", up(map[string]any{"send_calendar_invite_for_evaluations": 1}), "ValidationError")
	adm.Call(t, "frappe.client.set_value", up(map[string]any{"disable_signup": 0}), nil)
	v, err := env.P.Store.SingleValue(env.Ctx, env.P.Model.DB(env.Ctx), "Website Settings", "disable_signup")
	require.NoError(t, err)
	require.Equal(t, int64(0), v)
	adm.Call(t, "frappe.client.set_value", up(map[string]any{"disable_signup": 1}), nil)
	v, _ = env.P.Store.SingleValue(env.Ctx, env.P.Model.DB(env.Ctx), "Website Settings", "disable_signup")
	require.Equal(t, int64(1), v)
}
