package job_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/domain/job"
	"lms/internal/store"
)

func newJobArgs(title string, extra map[string]any) map[string]any {
	return map[string]any{"doc": jobDoc(title, extra)}
}

// Port of the job/application cases of lms/tests/security/test_private_file_reattach.py.
func TestPrivateFileReattach(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "student@x.com", "LMS Student")
	env.User(t, "victim@x.com", "LMS Student")
	student := env.Login(t, "student@x.com")
	victim := env.Login(t, "victim@x.com")
	t.Setenv("LMS_SMTP_HOST", "smtp.invalid") // outgoing mail configured

	var job map[string]any
	student.Call(t, "frappe.client.insert", newJobArgs("Job PFR", map[string]any{"company_email_address": "student@x.com"}), &job)
	jobName := job["name"].(string)

	t.Run("resume cannot name another user's file", func(t *testing.T) {
		secret := f.upload(t, victim, "resume-secret.txt")
		student.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
			"doctype": "LMS Job Application", "job": jobName, "user": "student@x.com", "resume": secret}}, "PermissionError")
		require.Empty(t, env.Mail.Sent)
		require.Empty(t, fileField(t, f, secret, "attached_to_doctype"))
	})

	t.Run("resume case variant cannot name the victim's file", func(t *testing.T) {
		f.upload(t, student, "RESUME-case.txt")
		secret := f.upload(t, victim, "resume-case.txt")
		student.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
			"doctype": "LMS Job Application", "job": jobName, "user": "student@x.com", "resume": secret}}, "PermissionError")
	})

	t.Run("resume with no matching file is rejected", func(t *testing.T) {
		student.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
			"doctype": "LMS Job Application", "job": jobName, "user": "student@x.com", "resume": "/files/does-not-exist.pdf"}}, "ValidationError")
		require.Empty(t, env.Mail.Sent)
		n, err := env.P.Store.Count(env.Ctx, env.P.Pool, store.ListQuery{Doctype: "LMS Job Application",
			Filters: store.Eq(map[string]any{"user": "student@x.com"})})
		require.NoError(t, err)
		require.Zero(t, n)
	})

	t.Run("own resume is emailed with its own content", func(t *testing.T) {
		own := f.upload(t, student, "resume-own.txt")
		student.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
			"doctype": "LMS Job Application", "job": jobName, "user": "student@x.com", "resume": own}}, nil)
		require.Len(t, env.Mail.Sent, 1)
		m := env.Mail.Sent[0]
		require.Equal(t, []string{"student@x.com"}, m.To)
		require.Equal(t, "New Job Applicant", m.Subject)
		require.Contains(t, m.HTML, "has applied for the job position Job PFR")
		require.Len(t, m.Attachments, 1)
		require.Equal(t, "resume-own.txt", m.Attachments[0].Name)
		require.Equal(t, "content of resume-own.txt", string(m.Attachments[0].Content))

		student.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
			"doctype": "LMS Job Application", "job": jobName, "user": "student@x.com", "resume": own}}, "ValidationError")
	})

	t.Run("company logo cannot publish another user's file", func(t *testing.T) {
		secret := f.upload(t, victim, "logo-secret.png")
		student.Fail(t, "frappe.client.insert", newJobArgs("Job Logo Theft", map[string]any{"company_logo": secret}), "PermissionError")
		require.EqualValues(t, 1, fileField(t, f, secret, "is_private"))
	})

	t.Run("own company logo is made public", func(t *testing.T) {
		own := f.upload(t, student, "logo-own.png")
		var out map[string]any
		student.Call(t, "frappe.client.insert", newJobArgs("Job Own Logo", map[string]any{"company_logo": own}), &out)
		public := "/files/logo-own.png"
		require.Equal(t, public, out["company_logo"])
		require.EqualValues(t, 0, fileField(t, f, public, "is_private"))
		resp, body := env.Guest().GetURL(public)
		require.Equal(t, 200, resp.StatusCode)
		require.Equal(t, "content of logo-own.png", string(body))
	})
}

func fileField(t *testing.T, f *fixture, url, field string) any {
	t.Helper()
	rows, err := f.env.P.Store.List(f.env.Ctx, f.env.P.Pool, store.ListQuery{Doctype: "File", Fields: []string{field},
		Filters: store.Eq(map[string]any{"file_url": url})})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	return rows[0][field]
}

func TestJobValidation(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "s@x.com", "LMS Student")
	cl := env.Login(t, "s@x.com")
	cl.Fail(t, "frappe.client.insert", newJobArgs("Bad Site", map[string]any{"company_website": "ftp://x.com"}), "ValidationError")
	cl.Fail(t, "frappe.client.insert", newJobArgs("Bad Site", map[string]any{"company_website": "example.com"}), "ValidationError")

	// autoname ignores a supplied name and keeps the "$" quirk of the Python pattern
	var out map[string]any
	cl.Call(t, "frappe.client.insert", newJobArgs("Data Engineer", map[string]any{"name": "custom"}), &out)
	require.Equal(t, "data-engineer-acme", out["name"])
	require.Equal(t, "s@x.com", out["owner"])
	// uniqueness is checked against LMS Course names, so a repeat title+company collides
	cl.Fail(t, "frappe.client.insert", newJobArgs("Data Engineer", nil), "DuplicateEntryError")
}

func TestJobPermissions(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "owner@x.com", "LMS Student")
	env.User(t, "s@x.com", "LMS Student")
	env.User(t, "a@x.com", "LMS Student")
	j := f.postJob(t, "owner@x.com", "Perm Job", nil)
	app := f.apply(t, "a@x.com", j)

	outsider := env.Login(t, "s@x.com")
	owner := env.Login(t, "owner@x.com")
	applicant := env.Login(t, "a@x.com")

	// Port of test_doc_permissions_many: Job Opportunity is read-if_owner for LMS Student.
	var perms map[string]map[string]any
	outsider.Call(t, "lms.lms.api.get_doc_permissions_many", map[string]any{"doctype": "Job Opportunity", "names": []any{j, "does-not-exist-xyz"}}, &perms)
	require.Empty(t, perms[j])
	require.Equal(t, perms[j], perms["does-not-exist-xyz"])

	outsider.Fail(t, "frappe.client.get", map[string]any{"doctype": "Job Opportunity", "name": j}, "PermissionError")
	outsider.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "Job Opportunity", "name": j, "fieldname": "status", "value": "Closed"}, "PermissionError")
	owner.Call(t, "frappe.client.set_value", map[string]any{"doctype": "Job Opportunity", "name": j, "fieldname": "status", "value": "Closed"}, nil)
	owner.Fail(t, "frappe.client.delete", map[string]any{"doctype": "Job Opportunity", "name": j}, "PermissionError")

	// The job owner gets read (only) on applications through the DocShare.
	var rows []map[string]any
	owner.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Job Application", "fields": []any{"name", "user", "creation", "resume", "job_title"},
		"filters": map[string]any{"job": j}}, &rows)
	require.Len(t, rows, 1)
	require.Equal(t, "Perm Job", rows[0]["job_title"])
	var count int
	owner.Call(t, "frappe.client.get_count", map[string]any{"doctype": "LMS Job Application", "filters": map[string]any{"job": j}}, &count)
	require.Equal(t, 1, count)
	owner.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Job Application", "name": app}, nil)
	owner.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Job Application", "name": app, "fieldname": "resume", "value": "/files/x.pdf"}, "PermissionError")

	applicant.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Job Application", "filters": map[string]any{"job": j, "user": "a@x.com"}}, &rows)
	require.Len(t, rows, 1)
	outsider.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Job Application", "filters": map[string]any{"job": j}}, &rows)
	require.Empty(t, rows)
	outsider.Fail(t, "frappe.client.get", map[string]any{"doctype": "LMS Job Application", "name": app}, "PermissionError")
	env.Guest().Fail(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Job Application"}, "")
}

func TestReport(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "sm@x.com", "System Manager")
	env.User(t, "s@x.com", "LMS Student")
	_, err := env.P.Pool.Exec(context.Background(), `UPDATE "user" SET user_type = 'System User' WHERE name = 'sm@x.com'`)
	require.NoError(t, err)
	j := f.postJob(t, "s@x.com", "Spam Job", nil)
	cl := env.Login(t, "s@x.com")
	cl.Call(t, "lms.job.doctype.job_opportunity.job_opportunity.report", map[string]any{"job": j, "reason": "spam"}, nil)
	require.Len(t, env.Mail.Sent, 1)
	m := env.Mail.Sent[0]
	require.Equal(t, []string{"sm@x.com"}, m.To)
	require.Equal(t, "User s has reported the job post "+j, m.Subject)
	require.Contains(t, m.HTML, `" spam "`)
	require.Contains(t, m.HTML, `<a href="https://lms.test/app/job-opportunity/`+j+`">`+j+`</a>`)

	for i := 0; i < 4; i++ {
		cl.Call(t, "lms.job.doctype.job_opportunity.job_opportunity.report", map[string]any{"job": j, "reason": "spam"}, nil)
	}
	cl.Fail(t, "lms.job.doctype.job_opportunity.job_opportunity.report", map[string]any{"job": j, "reason": "spam"}, "ValidationError")
	require.Len(t, env.Mail.Sent, 5)
	env.Guest().Fail(t, "lms.job.doctype.job_opportunity.job_opportunity.report", map[string]any{"job": j, "reason": "x"}, "AuthenticationError")
}

func TestUpdateJobOpenings(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "s@x.com", "LMS Student")
	old := f.postJob(t, "s@x.com", "Old", nil)
	fresh := f.postJob(t, "s@x.com", "Fresh", nil)
	ctx := context.Background()
	_, err := env.P.Pool.Exec(ctx, `UPDATE job_opportunity SET creation = $2 WHERE name = $1`, old, time.Now().AddDate(0, -4, 0))
	require.NoError(t, err)
	require.NoError(t, job.UpdateJobOpenings(ctx, env.P, time.Now()))
	require.Equal(t, "Closed", env.Get(t, "Job Opportunity", old).Str("status"))
	require.Equal(t, "Open", env.Get(t, "Job Opportunity", fresh).Str("status"))
}
