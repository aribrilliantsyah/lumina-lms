package job_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJobListingAndDetails(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "poster@x.com", "LMS Student")
	env.User(t, "s@x.com", "LMS Student")
	env.User(t, "m@x.com", "Moderator")
	open := f.postJob(t, "poster@x.com", "Go Developer", map[string]any{"work_mode": "Remote"})
	f.postJob(t, "poster@x.com", "Rust Developer", map[string]any{"type": "Contract", "location": "Berlin"})
	closed := f.postJob(t, "poster@x.com", "Old Job", map[string]any{"status": "Closed"})
	require.Equal(t, "go-developer-acme", open)
	f.apply(t, "s@x.com", open)

	guest := env.Guest()
	var jobs []map[string]any
	guest.Call(t, "lms.lms.api.get_job_opportunities", map[string]any{"filters": map[string]any{"status": "Open"}}, &jobs)
	require.Len(t, jobs, 2)
	require.Equal(t, "Rust Developer", jobs[0]["job_title"], "creation desc")
	j := jobs[1]
	require.Equal(t, "A job.", j["description"])
	require.EqualValues(t, 1, j["applicants"])
	for _, k := range []string{"job_title", "location", "country", "type", "work_mode", "company_name", "company_logo", "name", "creation", "description", "applicants"} {
		require.Contains(t, j, k)
	}
	require.NotContains(t, j, "owner")

	// filters outside the allow-list are dropped; or_filters search
	guest.Call(t, "lms.lms.api.get_job_opportunities", map[string]any{
		"filters":    map[string]any{"status": "Open", "owner": "nobody", "type": "Contract"},
		"or_filters": map[string]any{"location": []any{"like", "%Berl%"}, "company_website": "x"},
	}, &jobs)
	require.Len(t, jobs, 1)
	require.Equal(t, "Rust Developer", jobs[0]["job_title"])

	guest.Call(t, "lms.lms.api.get_job_opportunities", map[string]any{"filters": map[string]any{"status": "Open"}, "limit_page_length": 1, "limit_start": 1}, &jobs)
	require.Len(t, jobs, 1)
	require.Equal(t, "Go Developer", jobs[0]["job_title"])

	var n int
	guest.Call(t, "lms.lms.api.get_job_opportunities_count", map[string]any{"filters": map[string]any{"status": "Open"}}, &n)
	require.Equal(t, 2, n)
	// or_filters never narrow the count (Python passes them as debug)
	guest.Call(t, "lms.lms.api.get_job_opportunities_count", map[string]any{"filters": map[string]any{"status": "Open"},
		"or_filters": map[string]any{"job_title": []any{"like", "%Rust%"}}}, &n)
	require.Equal(t, 2, n)

	// closed jobs: only the owner's own unless Moderator
	guest.Call(t, "lms.lms.api.get_job_opportunities_count", map[string]any{"filters": map[string]any{"status": "Closed"}}, &n)
	require.Equal(t, 0, n)
	env.Login(t, "s@x.com").Call(t, "lms.lms.api.get_job_opportunities", map[string]any{"filters": map[string]any{"status": "Closed"}}, &jobs)
	require.Empty(t, jobs)
	env.Login(t, "poster@x.com").Call(t, "lms.lms.api.get_job_opportunities", map[string]any{"filters": map[string]any{"status": "Closed"}}, &jobs)
	require.Len(t, jobs, 1)
	require.Equal(t, closed, jobs[0]["name"])
	env.Login(t, "m@x.com").Call(t, "lms.lms.api.get_job_opportunities_count", map[string]any{"filters": map[string]any{"status": "Closed"}}, &n)
	require.Equal(t, 1, n)

	var d map[string]any
	guest.Call(t, "lms.lms.api.get_job_details", map[string]any{"job": open}, &d)
	require.Equal(t, "poster@x.com", d["owner"])
	require.Equal(t, "https://example.com", d["company_website"])
	require.Equal(t, "<p>A <b>job</b>.</p>", d["description"])
	require.EqualValues(t, 1, d["applicants"])

	r := guest.Post("lms.lms.api.get_job_details", map[string]any{"job": "missing"})
	require.Equal(t, 200, r.Status)
	require.JSONEq(t, "{}", string(r.Body), "None message is omitted")
	guest.Fail(t, "lms.lms.api.get_job_details", map[string]any{"job": []any{"x"}}, "ValidationError")
}

func TestApplicationUsers(t *testing.T) {
	f := newFixture(t)
	env := f.env
	env.User(t, "poster@x.com", "LMS Student")
	env.User(t, "a@x.com", "LMS Student")
	env.User(t, "b@x.com", "LMS Student")
	j := f.postJob(t, "poster@x.com", "Job A", nil)
	other := f.postJob(t, "b@x.com", "Job B", nil)
	f.apply(t, "a@x.com", j)
	f.apply(t, "b@x.com", other)

	args := map[string]any{"user_names": []any{"a@x.com", "b@x.com"}}
	var users []map[string]any
	env.Login(t, "poster@x.com").Call(t, "lms.lms.api.get_application_users", args, &users)
	require.Len(t, users, 1, "the job owner sees applicants of their own job only")
	require.Equal(t, "a@x.com", users[0]["name"])
	require.Contains(t, users[0], "full_name")
	require.Contains(t, users[0], "user_image")
	require.Equal(t, "a@x.com", users[0]["email"])

	env.Login(t, "a@x.com").Call(t, "lms.lms.api.get_application_users", args, &users)
	require.Len(t, users, 1)
	require.Equal(t, "a@x.com", users[0]["name"])

	env.Login(t, "Administrator").Call(t, "lms.lms.api.get_application_users", map[string]any{"user_names": `["a@x.com","b@x.com"]`}, &users)
	require.Len(t, users, 2)

	env.Login(t, "a@x.com").Call(t, "lms.lms.api.get_application_users", map[string]any{"user_names": []any{}}, &users)
	require.Empty(t, users)
	env.Guest().Fail(t, "lms.lms.api.get_application_users", args, "AuthenticationError")
}
