package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/store"
)

func uploadCSV(t *testing.T, cl *apptest.Client, name, body string) string {
	t.Helper()
	r := cl.Upload(t, name, []byte(body), map[string]string{"is_private": "1"})
	var f map[string]any
	r.Decode(t, &f)
	return f["file_url"].(string)
}

func TestDataImportFlow(t *testing.T) {
	e := env(t)
	e.User(t, "m@x.com", "Moderator")
	e.User(t, "i1@x.com", "Course Creator")
	e.User(t, "i2@x.com", "Course Creator")
	e.Insert(t, document.Doc{"doctype": "LMS Category", "category": "Science"})
	adm := e.Login(t, "Administrator")

	csv := "Title,Short Introduction,Description,Category,Bogus,Instructor (Instructors)\n" +
		"Imported One,Intro,Desc,Science,x,i1@x.com\n" +
		",,,,,i2@x.com\n" +
		"Imported Two,Intro,Desc,Nope,x,\n" +
		",Missing title,,,,\n"
	fileURL := uploadCSV(t, adm, "courses.csv", csv)

	var di map[string]any
	adm.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Data Import",
		"reference_doctype": "LMS Course", "import_type": "Insert New Records", "import_file": fileURL, "mute_emails": 1}}, &di)
	name := di["name"].(string)
	require.Contains(t, name, "LMS Course Import on")
	require.Equal(t, "Pending", di["status"])
	require.EqualValues(t, 3, di["payload_count"])

	var prev map[string]any
	adm.Call(t, "frappe.core.doctype.data_import.data_import.get_preview_from_template", map[string]any{"data_import": name}, &prev)
	cols := prev["columns"].([]any)
	require.Equal(t, "Sr. No", cols[0].(map[string]any)["header_title"])
	require.Equal(t, "title", cols[1].(map[string]any)["df"].(map[string]any)["fieldname"])
	require.Equal(t, true, cols[5].(map[string]any)["skip_import"])
	require.Len(t, prev["data"], 4)
	require.Equal(t, float64(2), prev["data"].([]any)[0].([]any)[0])
	warnings, _ := json.Marshal(prev["warnings"])
	require.Contains(t, string(warnings), "Cannot match column")
	require.Contains(t, string(warnings), "The following values do not exist for LMS Category: Nope")

	var started bool
	adm.Call(t, "frappe.core.doctype.data_import.data_import.form_start_import", map[string]any{"data_import": name}, &started)
	require.True(t, started)

	var logs []map[string]any
	adm.Call(t, "frappe.core.doctype.data_import.data_import.get_import_logs", map[string]any{"data_import": name}, &logs)
	require.Len(t, logs, 3)
	require.Equal(t, float64(1), logs[0]["success"])
	require.Equal(t, "[2,3]", logs[0]["row_indexes"])
	course := e.Get(t, "LMS Course", logs[0]["docname"].(string))
	require.Equal(t, "Imported One", course["title"])
	require.Len(t, course.Children("instructors"), 2)
	require.Equal(t, float64(0), logs[1]["success"])
	require.NotEmpty(t, logs[1]["messages"])
	require.Equal(t, float64(0), logs[2]["success"])
	require.Equal(t, "Partial Success", e.Get(t, "Data Import", name)["status"])

	// Retry keeps the successful rows and re-runs only the failed ones.
	adm.Call(t, "frappe.core.doctype.data_import.data_import.form_start_import", map[string]any{"data_import": name}, nil)
	adm.Call(t, "frappe.core.doctype.data_import.data_import.get_import_logs", map[string]any{"data_import": name}, &logs)
	require.Len(t, logs, 3)
	n, _ := e.P.Model.Count(e.Ctx, store.ListQuery{Doctype: "LMS Course", Filters: store.Eq(map[string]any{"title": "Imported One"})})
	require.EqualValues(t, 1, n)

	// Non System Managers cannot see or run imports.
	mod := e.Login(t, "m@x.com")
	mod.Fail(t, "frappe.core.doctype.data_import.data_import.get_import_logs", map[string]any{"data_import": name}, "PermissionError")
	mod.Fail(t, "frappe.core.doctype.data_import.data_import.form_start_import", map[string]any{"data_import": name}, "PermissionError")
}

func TestDataImportColumnMapping(t *testing.T) {
	e := env(t)
	adm := e.Login(t, "Administrator")
	fileURL := uploadCSV(t, adm, "cats.csv", "Name of category\nMaths\nArt\n")
	var di map[string]any
	adm.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Data Import",
		"reference_doctype": "LMS Category", "import_type": "Insert New Records", "import_file": fileURL,
		"template_options": `{"column_to_field_map": {"0": "category"}}`}}, &di)
	var prev map[string]any
	adm.Call(t, "frappe.core.doctype.data_import.data_import.get_preview_from_template", map[string]any{"data_import": di["name"]}, &prev)
	col := prev["columns"].([]any)[1].(map[string]any)
	require.Equal(t, "category", col["map_to_field"])
	adm.Call(t, "frappe.core.doctype.data_import.data_import.form_start_import", map[string]any{"data_import": di["name"]}, nil)
	require.True(t, e.Exists("LMS Category", "Maths"))
	require.True(t, e.Exists("LMS Category", "Art"))
	require.Equal(t, "Success", e.Get(t, "Data Import", di["name"].(string))["status"])
}

func TestDownloadTemplate(t *testing.T) {
	e := env(t)
	e.User(t, "s@x.com", "LMS Student")
	e.Insert(t, document.Doc{"doctype": "LMS Category", "category": "Science"})
	adm := e.Login(t, "Administrator")
	get := func(cl *apptest.Client, q url.Values) (*http.Response, []byte) {
		return cl.GetURL("/api/method/frappe.core.doctype.data_import.data_import.download_template?" + q.Encode())
	}
	fields, _ := json.Marshal(map[string][]string{"LMS Category": {"name", "category"}})
	resp, body := get(adm, url.Values{"doctype": {"LMS Category"}, "export_fields": {string(fields)},
		"export_records": {"all"}, "file_type": {"CSV"}})
	require.Equal(t, 200, resp.StatusCode, string(body))
	require.Contains(t, resp.Header.Get("Content-Disposition"), "LMS Category.csv")
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	require.Equal(t, "ID,Category", lines[0])
	require.Contains(t, string(body), "Science,Science")

	resp, body = get(adm, url.Values{"doctype": {"LMS Course"}, "export_records": {"blank_template"}, "file_type": {"Excel"}})
	require.Equal(t, 200, resp.StatusCode)
	rows, err := readXLSX(body)
	require.NoError(t, err)
	require.Equal(t, "ID", rows[0][0])
	require.Contains(t, rows[0], "Title")
	require.Len(t, rows, 1)

	resp, _ = get(e.Login(t, "s@x.com"), url.Values{"doctype": {"LMS Category"}, "file_type": {"CSV"}})
	require.Equal(t, 403, resp.StatusCode)
}

func TestReadTable(t *testing.T) {
	xl, err := writeXLSX("S", [][]string{{"a", "b"}, {"1", "x & y"}})
	require.NoError(t, err)
	rows, err := readTable("f.xlsx", xl)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"a", "b"}, {"1", "x & y"}}, rows)
	rows, err = readTable("f.csv", []byte("\ufeffa,b\n\n1,2\n"))
	require.NoError(t, err)
	require.Equal(t, [][]string{{"a", "b"}, {"1", "2"}}, rows)
	_, err = readTable("f.pdf", []byte("x"))
	require.Error(t, err)
}
