package desk_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain/all"
)

func steps(t *testing.T, cl *apptest.Client) map[string]bool {
	t.Helper()
	var out map[string][]map[string]any
	cl.Call(t, "frappe.onboarding.get_onboarding_status", nil, &out)
	got := map[string]bool{}
	for _, s := range out["learning_onboarding_status"] {
		got[s["name"].(string)] = s["completed"].(bool)
	}
	return got
}

// The Getting started checklist follows the data, so adding a lesson from the
// course outline (which never called the old tick) still completes the step.
func TestOnboardingFollowsTheData(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	admin := env.Login(t, "Administrator")
	got := steps(t, admin)
	require.Len(t, got, 8)
	require.False(t, got["create_first_course"])
	require.False(t, got["create_first_lesson"])

	course := env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Go", "short_introduction": "i", "description": "<p>d</p>"})
	ch := env.Insert(t, document.Doc{"doctype": "Course Chapter", "course": course.Name(), "title": "Intro"})
	env.Insert(t, document.Doc{"doctype": "Course Lesson", "course": course.Name(), "chapter": ch.Name(), "title": "Hello", "body": "x"})

	got = steps(t, admin)
	require.True(t, got["create_first_course"])
	require.True(t, got["create_first_chapter"])
	require.True(t, got["create_first_lesson"])
	require.False(t, got["create_first_quiz"])
	require.False(t, got["create_first_batch"])

	// A step ticked (or skipped) by the user stays ticked.
	admin.Call(t, "frappe.onboarding.update_user_onboarding_status", map[string]any{
		"appName": "learning", "steps": `[{"name":"create_first_quiz","completed":true}]`}, nil)
	require.True(t, steps(t, admin)["create_first_quiz"])
}
