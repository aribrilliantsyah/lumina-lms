package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
)

func env(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "admin", Register: Register, Mount: Mount})
}

func TestSystemPreferences(t *testing.T) {
	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	mod := e.Login(t, "m@x.com")
	var out map[string]any
	mod.Call(t, "lms.lms.api.get_system_preferences", nil, &out)
	require.Equal(t, "en", out["language"])
	require.Contains(t, out["timezones"], "Asia/Jakarta")
	mod.Fail(t, "lms.lms.api.set_system_preferences", map[string]any{"language": "de"}, "PermissionError")

	adm := e.Login(t, "Administrator")
	adm.Fail(t, "lms.lms.api.set_system_preferences", map[string]any{"language": "xx"}, "ValidationError")
	adm.Fail(t, "lms.lms.api.set_system_preferences", map[string]any{"time_zone": "Mars/Base"}, "ValidationError")
	adm.Call(t, "lms.lms.api.set_system_preferences", map[string]any{"language": "de", "time_zone": "Europe/Berlin"}, nil)
	adm.Call(t, "lms.lms.api.get_system_preferences", nil, &out)
	require.Equal(t, "de", out["language"])
	require.Equal(t, "Europe/Berlin", out["time_zone"])
}

func TestCapturePersona(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		fmt.Fprintf(w, `{"message": {"name": "P-1", "echo": %q}}`, r.Form.Get("response"))
	}))
	defer srv.Close()
	old := personaURL
	personaURL = srv.URL
	defer func() { personaURL = old }()

	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	e.Login(t, "m@x.com").Fail(t, "lms.lms.api.capture_user_persona", map[string]any{"responses": `{"a":1}`}, "PermissionError")
	var out map[string]any
	e.Login(t, "Administrator").Call(t, "lms.lms.api.capture_user_persona", map[string]any{"responses": `{"a":1}`}, &out)
	require.Equal(t, `{"a":1}`, out["message"].(map[string]any)["echo"])
	v, _ := e.P.Store.SingleValue(e.Ctx, e.P.Model.DB(e.Ctx), "LMS Settings", "persona_captured")
	require.Equal(t, int64(1), v)
}

func TestCapturePersonaStaysLocalByDefault(t *testing.T) {
	require.Equal(t, "", personaURL, "persona answers must not leave the server unless configured")
	e := env(t)
	var out map[string]any
	e.Login(t, "Administrator").Call(t, "lms.lms.api.capture_user_persona", map[string]any{"responses": `{"a":1}`}, &out)
	v, _ := e.P.Store.SingleValue(e.Ctx, e.P.Model.DB(e.Ctx), "LMS Settings", "persona_captured")
	require.Equal(t, int64(1), v)
}

func TestMetaInfo(t *testing.T) {
	e := env(t)
	e.User(t, "i@x.com", "Course Creator")
	e.User(t, "j@x.com", "Course Creator")
	e.User(t, "s@x.com", "LMS Student")
	course := e.InsertAs(t, "i@x.com", document.Doc{"doctype": "LMS Course", "title": "Meta Course",
		"short_introduction": "x", "description": "x", "instructors": []any{map[string]any{"instructor": "i@x.com"}}}).Name()
	tags := []any{map[string]any{"key": "description", "value": "<b>Hello</b>"}, map[string]any{"key": "keywords", "value": "go"}}

	e.Login(t, "s@x.com").Fail(t, "lms.lms.api.update_meta_info", map[string]any{"meta_type": "courses", "route": course, "meta_tags": tags}, "PermissionError")
	e.Login(t, "j@x.com").Fail(t, "lms.lms.api.update_meta_info", map[string]any{"meta_type": "courses", "route": course, "meta_tags": tags}, "ValidationError")
	e.Login(t, "j@x.com").Fail(t, "lms.lms.api.update_meta_info", map[string]any{"meta_type": "users", "route": course, "meta_tags": tags}, "ValidationError")

	ins := e.Login(t, "i@x.com")
	ins.Call(t, "lms.lms.api.update_meta_info", map[string]any{"meta_type": "courses", "route": course, "meta_tags": tags}, nil)
	var rows []map[string]any
	ins.Call(t, "lms.lms.api.get_meta_info", map[string]any{"type": "courses", "route": course}, &rows)
	require.Len(t, rows, 2)
	got := map[string]any{}
	for _, r := range rows {
		got[r["key"].(string)] = r["value"]
	}
	require.Equal(t, "Hello", got["description"])

	ins.Call(t, "lms.lms.api.update_meta_info", map[string]any{"meta_type": "courses", "route": course,
		"meta_tags": []any{map[string]any{"key": "description", "value": ""}, map[string]any{"key": "keywords", "value": "rust"}}}, nil)
	ins.Call(t, "lms.lms.api.get_meta_info", map[string]any{"type": "courses", "route": course}, &rows)
	require.Len(t, rows, 1)
	require.Equal(t, "rust", rows[0]["value"])

	e.Login(t, "s@x.com").Call(t, "lms.lms.api.get_meta_info", map[string]any{"type": "batches", "route": "nope"}, &rows)
	require.Empty(t, rows)
}

func TestDeleteCategoryAndDocuments(t *testing.T) {
	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	e.User(t, "i@x.com", "Course Creator")
	e.Insert(t, document.Doc{"doctype": "LMS Category", "category": "Science"})
	course := e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Cat Course", "short_introduction": "x",
		"description": "x", "category": "Science"}).Name()

	e.Login(t, "i@x.com").Fail(t, "lms.lms.api.delete_category", map[string]any{"category": "Science"}, "PermissionError")
	mod := e.Login(t, "m@x.com")
	mod.Fail(t, "lms.lms.api.delete_category", map[string]any{"category": "Nope"}, "ValidationError")
	var out map[string]any
	mod.Call(t, "lms.lms.api.delete_category", map[string]any{"category": "Science"}, &out)
	require.Equal(t, float64(1), out["LMS Course"])
	require.Equal(t, float64(0), out["LMS Batch"])
	require.False(t, e.Exists("LMS Category", "Science"))
	require.Nil(t, e.Get(t, "LMS Course", course)["category"])

	q1 := e.Insert(t, document.Doc{"doctype": "LMS Quiz", "title": "Q1", "passing_percentage": 50}).Name()
	q2 := e.Insert(t, document.Doc{"doctype": "LMS Quiz", "title": "Q2", "passing_percentage": 50}).Name()
	e.Login(t, "i@x.com").Fail(t, "lms.lms.api.delete_documents", map[string]any{"doctype": "LMS Quiz", "documents": []any{q1}}, "PermissionError")
	mod.Fail(t, "lms.lms.api.delete_documents", map[string]any{"doctype": "User", "documents": []any{"i@x.com"}}, "ValidationError")
	mod.Fail(t, "lms.lms.api.delete_documents", map[string]any{"doctype": "LMS Quiz", "documents": []any{" "}}, "ValidationError")
	mod.Call(t, "lms.lms.api.delete_documents", map[string]any{"doctype": "LMS Quiz", "documents": []any{q1, q2}}, nil)
	require.False(t, e.Exists("LMS Quiz", q1))
	require.False(t, e.Exists("LMS Quiz", q2))
}

func TestClearDemoData(t *testing.T) {
	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	e.User(t, "s@x.com", "LMS Student")
	e.User(t, "john.doe@example.com", "LMS Student")
	e.Insert(t, document.Doc{"doctype": "LMS Quiz", "title": "Do you know Lumina?", "passing_percentage": 50})
	course := e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "A guide to Lumina", "short_introduction": "x", "description": "x"}).Name()
	e.Login(t, "s@x.com").Fail(t, "lms.lms.api.clear_demo_data", nil, "PermissionError")
	e.Login(t, "m@x.com").Call(t, "lms.lms.api.clear_demo_data", nil, nil)
	require.False(t, e.Exists("LMS Course", course))
	require.False(t, e.Exists("User", "john.doe@example.com"))
	v, _ := e.P.Store.SingleValue(e.Ctx, e.P.Model.DB(e.Ctx), "LMS Settings", "demo_data_present")
	require.Equal(t, int64(0), v)
}
