package job_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/job"
)

type fixture struct {
	env *apptest.Env
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{env: apptest.New(t, domain.Area{Name: "job", Register: job.Register, Mount: job.Mount})}
}

func jobDoc(title string, extra map[string]any) map[string]any {
	d := map[string]any{
		"doctype": "Job Opportunity", "job_title": title, "location": "Remote", "type": "Full Time",
		"description": "<p>A <b>job</b>.</p>", "company_name": "Acme", "company_website": "https://example.com",
		"company_email_address": "jobs@acme.test", "company_logo": "https://example.com/logo.png", "country": "India",
	}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

// postJob inserts a job as owner (sudo) and returns its name.
func (f *fixture) postJob(t *testing.T, owner, title string, extra map[string]any) string {
	t.Helper()
	return f.env.InsertAs(t, owner, document.Doc(jobDoc(title, extra))).Name()
}

// upload uploads a private file as user and returns its URL.
func (f *fixture) upload(t *testing.T, cl *apptest.Client, name string) string {
	t.Helper()
	r := cl.Upload(t, name, []byte("content of "+name), map[string]string{"is_private": "1"})
	require.Equal(t, 200, r.Status, string(r.Body))
	var out map[string]any
	r.Decode(t, &out)
	return out["file_url"].(string)
}

// apply inserts an application by user (sudo) with a resume File they own.
func (f *fixture) apply(t *testing.T, user, job string) string {
	t.Helper()
	url := "/files/resume-" + user + "-" + job + ".pdf"
	f.env.InsertAs(t, user, document.Doc{"doctype": "File", "file_name": "resume.pdf", "file_url": url, "is_private": 0})
	return f.env.InsertAs(t, user, document.Doc{"doctype": "LMS Job Application", "job": job, "user": user, "resume": url}).Name()
}
