package community_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

// Port of lms/tests/security/test_chart_data_access.py.
func TestChartDataAccess(t *testing.T) {
	env := newEnv(t)
	env.User(t, "chart-student@x.com", "LMS Student")
	env.User(t, "chart-mod@x.com", "Moderator")
	for _, n := range []string{"Probe Public", "Probe Private"} {
		env.Insert(t, document.Doc{"doctype": "Dashboard Chart", "chart_name": n, "chart_type": "Count", "document_type": "User",
			"based_on": "creation", "is_public": map[bool]int{true: 1}[n == "Probe Public"], "filters_json": "[]"})
	}
	callers := []string{"Guest", "chart-student@x.com", "chart-mod@x.com", "Administrator"}
	for _, u := range callers {
		cl := env.Guest()
		if u != "Guest" {
			cl = env.Login(t, u)
		}
		for _, chart := range []string{"Probe Public", "Probe Private"} {
			cl.Fail(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": chart}, "PermissionError")
		}
	}
	g := env.Guest()
	g.Fail(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": "No Such Chart"}, "PermissionError")
	for _, v := range []any{[]string{"New Signups"}, map[string]any{"name": "New Signups"}, 1} {
		g.Fail(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": v}, "PermissionError")
	}

	// guest reads every statistics chart
	for _, chart := range []string{"New Signups", "Course Enrollments", "Certification"} {
		var rows []map[string]any
		g.Call(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": chart}, &rows)
		require.NotEmpty(t, rows, chart)
		require.Len(t, rows[0], 2)
		require.Contains(t, rows[0], "date")
		require.Contains(t, rows[0], "count")
	}

	// new signups still counts users
	env.User(t, "chart-signup@x.com", "LMS Student")
	backdated := time.Now().AddDate(0, 0, -5).Format("2006-01-02")
	_, err := env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET creation = $1::date WHERE name = 'chart-signup@x.com'`, backdated)
	require.NoError(t, err)
	var rows []map[string]any
	g.Call(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": "New Signups"}, &rows)
	counts := map[string]float64{}
	for _, r := range rows {
		counts[r["date"].(string)[:10]] = r["count"].(float64)
	}
	require.GreaterOrEqual(t, counts[backdated], 1.0, counts)

	// private statistics chart: refused to guest, allowed to admin
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE dashboard_chart SET is_public = 0 WHERE name = 'New Signups'`)
	require.NoError(t, err)
	g.Fail(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": "New Signups"}, "PermissionError")
	env.Login(t, "Administrator").Call(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": "New Signups"}, &rows)
	require.NotEmpty(t, rows)

	// an allowed chart deleted from the site is refused, not 500
	_, err = env.P.Pool.Exec(env.Ctx, `DELETE FROM dashboard_chart WHERE name = 'Course Enrollments'`)
	require.NoError(t, err)
	g.Fail(t, "lms.lms.utils.get_chart_data", map[string]any{"chart_name": "Course Enrollments"}, "PermissionError")

	var details map[string]any
	g.Call(t, "lms.lms.api.get_chart_details", nil, &details)
	require.Equal(t, float64(3), details["users"])
	require.Contains(t, details, "completions")
}
