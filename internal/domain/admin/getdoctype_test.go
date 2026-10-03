package admin

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

func TestGetDoctype(t *testing.T) {
	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	cl := e.Login(t, "m@x.com")
	r := cl.Post("frappe.desk.form.load.getdoctype", map[string]any{"doctype": "LMS Course", "with_parent": 1})
	require.Equal(t, 200, r.Status, string(r.Body))
	var out struct {
		Docs []map[string]any `json:"docs"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &out))
	names := []string{}
	for _, d := range out.Docs {
		names = append(names, d["name"].(string))
	}
	require.Equal(t, "LMS Course", names[0])
	require.Contains(t, names, "Course Instructor")
	course := out.Docs[0]
	require.Equal(t, "title", course["title_field"])
	var title, published map[string]any
	for _, f := range course["fields"].([]any) {
		m := f.(map[string]any)
		switch m["fieldname"] {
		case "title":
			title = m
		case "published_on":
			published = m
		}
	}
	require.Equal(t, float64(1), title["reqd"])
	require.Equal(t, "Data", title["fieldtype"])
	require.Contains(t, published, "depends_on")
	require.NotEmpty(t, course["permissions"])

	// with_parent on a child table returns the parent's bundle.
	r = cl.Post("frappe.desk.form.load.getdoctype", map[string]any{"doctype": "Course Instructor", "with_parent": 1})
	var child map[string]any
	require.NoError(t, json.Unmarshal(r.Body, &child))
	require.NotEmpty(t, child["parent_dt"])
	require.Equal(t, child["parent_dt"], child["docs"].([]any)[0].(map[string]any)["name"])

	cl.Fail(t, "frappe.desk.form.load.getdoctype", map[string]any{"doctype": "Nope"}, "DoesNotExistError")
	require.Equal(t, 401, e.Guest().Post("frappe.desk.form.load.getdoctype", map[string]any{"doctype": "LMS Course"}).Status)
}

func TestGetFieldCurrency(t *testing.T) {
	e := env(t)
	e.User(t, "s@x.com", "LMS Student")
	cl := e.Login(t, "s@x.com")
	var cur any
	cl.Call(t, "frappe.meta.get_field_currency", map[string]any{"df": map[string]any{"options": "currency"},
		"doc": map[string]any{"currency": "EUR"}}, &cur)
	require.Equal(t, "EUR", cur)
	// None answers {} (no message key), like Frappe.
	r := cl.Post("frappe.meta.get_field_currency", map[string]any{"df": map[string]any{"options": ""}, "doc": map[string]any{}})
	require.Equal(t, 200, r.Status)
	require.JSONEq(t, `{}`, string(r.Body))

	course := e.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Paid", "short_introduction": "x", "description": "x",
		"published": 1, "paid_course": 1, "course_price": 10, "currency": "USD"}).Name()
	adm := e.Login(t, "Administrator")
	adm.Call(t, "frappe.meta.get_field_currency", map[string]any{"df": map[string]any{"options": "LMS Course:course:currency"},
		"doc": map[string]any{"course": course}}, &cur)
	require.Equal(t, "USD", cur)
}
