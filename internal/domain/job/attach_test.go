package job_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/store"
)

// The resume is attached to the application on save, so the job poster
// (who reads the application through its share) can download it while
// other users cannot.
func TestResumeAttachedAndReadableByJobOwner(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "owner@x.com", "LMS Student")
	env.User(t, "a@x.com", "LMS Student")
	env.User(t, "s@x.com", "LMS Student")
	j := f.postJob(t, "owner@x.com", "Attach Job", nil)

	applicant := env.Login(t, "a@x.com")
	resume := f.upload(t, applicant, "cv.pdf")
	var app map[string]any
	applicant.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Job Application", "job": j, "user": "a@x.com", "resume": resume}}, &app)

	rows, err := env.P.Store.List(env.Ctx, env.P.Pool, storeFileQuery(resume))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "LMS Job Application", rows[0].Str("attached_to_doctype"))
	require.Equal(t, app["name"], rows[0].Str("attached_to_name"))
	require.Equal(t, "resume", rows[0].Str("attached_to_field"))

	resp, _ := env.Login(t, "owner@x.com").GetURL(resume)
	require.Equal(t, 200, resp.StatusCode)
	resp, _ = env.Login(t, "s@x.com").GetURL(resume)
	require.NotEqual(t, 200, resp.StatusCode)
}

func storeFileQuery(url string) store.ListQuery {
	return store.ListQuery{Doctype: "File", Fields: []string{"*"}, Filters: store.Eq(map[string]any{"file_url": url})}
}
