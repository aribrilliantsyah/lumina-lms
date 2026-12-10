package extapi_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain/all"
	"lms/internal/extapi"
)

func TestParticipantTrainings(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	inst := env.User(t, "inst@x.com", "Course Creator")
	learner := env.User(t, "budi@example.com", "LMS Student")

	env.Insert(t, document.Doc{
		"doctype":            "LMS Course",
		"title":              "Go Backend Mastery",
		"short_introduction": "Intro Go",
		"description":        "Full Go Backend course",
		"published":          1,
		"instructors":        []any{map[string]any{"instructor": inst}},
	})
	var courseID string
	require.NoError(t, env.P.Pool.QueryRow(t.Context(), `SELECT name FROM lms_course WHERE title = 'Go Backend Mastery'`).Scan(&courseID))

	// Enroll learner with 75% progress.
	enr := env.Insert(t, document.Doc{
		"doctype": "LMS Enrollment", "member": learner, "course": courseID, "progress": 75.0,
	})
	require.NotEmpty(t, enr)

	// Issue a published certificate (uploaded source to bypass completion check in test).
	env.Insert(t, document.Doc{
		"doctype":            "LMS Certificate",
		"member":             learner,
		"course":             courseID,
		"course_title":       "Go Backend Mastery",
		"certificate_number": "CERT-2026-00099",
		"published":          1,
		"source":             "Uploaded",
		"certificate_file":   "/files/cert.pdf",
		"issue_date":         "2026-12-01",
	})

	_, keyNoScope := newKey(t, admin, map[string]any{"name": "courses-only", "scopes": []string{extapi.ScopeCoursesRead}})
	r := call(t, env, http.MethodGet, "/api/v1/participants/budi@example.com/trainings", keyNoScope, nil)
	require.Equal(t, http.StatusForbidden, r.Status)

	_, key := newKey(t, admin, map[string]any{"name": "daksara", "scopes": []string{extapi.ScopeParticipantsRead}})
	r = call(t, env, http.MethodGet, "/api/v1/participants/budi@example.com/trainings", key, nil)
	require.Equal(t, http.StatusOK, r.Status)

	data := r.Body["data"].(map[string]any)
	require.Equal(t, "budi@example.com", data["email"])
	courses := data["courses"].([]any)
	require.Len(t, courses, 1)
	c0 := courses[0].(map[string]any)
	require.Equal(t, courseID, c0["id"])
	require.Equal(t, "Go Backend Mastery", c0["title"])
	require.EqualValues(t, 75, c0["progress"])
	require.Equal(t, false, c0["completed"])
	require.Contains(t, c0["sso_url"], "/sso/dak/start?redirect-to=")

	certs := data["certificates"].([]any)
	require.Len(t, certs, 1)
	cert0 := certs[0].(map[string]any)
	require.Equal(t, "CERT-2026-00099", cert0["number"])
	require.Contains(t, cert0["verify_url"], "/verify?number=CERT-2026-00099")
}
