package evaluation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain"
)

// fakeGoogle serves the token and calendar endpoints.
func fakeGoogle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch {
		case r.URL.Path == "/token" && r.PostForm.Get("grant_type") == "authorization_code":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "refresh_token": "rt-" + r.PostForm.Get("code")})
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at"})
		case strings.HasSuffix(r.URL.Path, "/events"):
			require.Equal(t, "Bearer at", r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "gev1", "hangoutLink": "https://meet.google.com/abc"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldT, oldC := googleTokenURL, googleCalendarAPI
	googleTokenURL, googleCalendarAPI = srv.URL+"/token", srv.URL
	t.Cleanup(func() { googleTokenURL, googleCalendarAPI = oldT, oldC })
}

func TestGoogleCalendarAndJobs(t *testing.T) {
	fakeGoogle(t)
	env := apptest.New(t, domain.Area{Name: "evaluation", Register: Register, Mount: Mount})
	env.User(t, "ev@x.com", "Batch Evaluator")
	env.User(t, "st@x.com", "LMS Student")
	env.User(t, "other@x.com", "Batch Evaluator")
	ev := env.Login(t, "ev@x.com")

	var cal string
	ev.Call(t, "lms.lms.api.ensure_evaluator_calendar", nil, &cal)
	authz := map[string]any{"g_calendar": cal, "reauthorize": 1}
	ev.Fail(t, "frappe.integrations.doctype.google_calendar.google_calendar.authorize_access", authz, "ValidationError")

	_, err := env.P.Model.Update(env.Ctx, "Google Settings", "Google Settings", document.Doc{"enable": 1, "client_id": "cid", "client_secret": "sec"})
	require.NoError(t, err)
	var out map[string]string
	ev.Call(t, "frappe.integrations.doctype.google_calendar.google_calendar.authorize_access", authz, &out)
	u, err := url.Parse(out["url"])
	require.NoError(t, err)
	require.Equal(t, "cid", u.Query().Get("client_id"))
	require.Equal(t, cal, u.Query().Get("state"))
	require.True(t, strings.HasSuffix(u.Query().Get("redirect_uri"), oauthCallbackPath))
	env.Login(t, "other@x.com").Fail(t, "frappe.integrations.doctype.google_calendar.google_calendar.authorize_access", authz, "PermissionError")

	// OAuth callback stores the code and refresh token.
	resp, _ := ev.GetURL(oauthCallbackPath + "?state=" + url.QueryEscape(cal) + "&code=xyz")
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "/lms/user/ev@x.com", resp.Header.Get("Location"))
	stored := env.Get(t, "Google Calendar", cal)
	require.Equal(t, "xyz", stored["authorization_code"])
	require.Equal(t, "rt-xyz", stored["refresh_token"])
	var details map[string]any
	ev.Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": "ev@x.com"}, &details)
	require.Equal(t, "xyz", details["is_authorized"])

	// setup_calendar_event creates an Event and stores the Meet link.
	course := env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "C", "description": "d", "short_introduction": "s",
		"published": 1, "evaluator": "ev@x.com", "instructors": []any{map[string]any{"instructor": "ev@x.com"}}}).Name()
	env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": "st@x.com", "course": course})
	date := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	req := env.InsertAs(t, "st@x.com", document.Doc{"doctype": "LMS Certificate Request", "course": course, "member": "st@x.com",
		"date": date, "start_time": "09:00:00", "end_time": "10:00:00", "status": "Upcoming"}).Name()
	env.Login(t, "st@x.com").Call(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.setup_calendar_event", map[string]any{"eval_name": req}, nil)
	require.Equal(t, "https://meet.google.com/abc", env.Get(t, "LMS Certificate Request", req)["google_meet_link"])
	var n int
	db := env.P.Model.DB(env.Ctx)
	require.NoError(t, db.QueryRow(env.Ctx, `SELECT count(*) FROM event WHERE google_meet_link = 'https://meet.google.com/abc' AND subject = 'Evaluation of st'`).Scan(&n))
	require.Equal(t, 1, n)

	// cancel_evaluation removes the event and its participants.
	env.Login(t, "st@x.com").Call(t, "lms.lms.api.cancel_evaluation", map[string]any{"evaluation": map[string]any{
		"name": req, "member": "st@x.com", "member_name": "st", "date": date}}, nil)
	require.NoError(t, db.QueryRow(env.Ctx, `SELECT count(*) FROM event WHERE subject = 'Evaluation of st'`).Scan(&n))
	require.Zero(t, n)

	// mark_eval_as_completed: a past request becomes Completed.
	past := env.Insert(t, document.Doc{"doctype": "LMS Certificate Request", "course": course, "member": "st@x.com",
		"date": time.Now().AddDate(0, 0, -2).Format("2006-01-02"), "start_time": "09:00:00", "end_time": "10:00:00"}).Name()
	require.NoError(t, env.P.Store.SetValue(env.Ctx, db, requestDT, past, document.Doc{"status": "Upcoming"}))
	require.NoError(t, markEvalsCompleted(systemCtx(context.Background()), env.P))
	require.Equal(t, "Completed", env.Get(t, "LMS Certificate Request", past)["status"])
	require.NoError(t, scheduleEvals(systemCtx(context.Background()), env.P))
}

func TestTimezoneHelpers(t *testing.T) {
	require.Equal(t, "Asia/Kolkata (GMT+5:30)", formatTimezone("Asia/Kolkata", time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)))
	require.Equal(t, "America/Los_Angeles (GMT-8:00)", formatTimezone("America/Los_Angeles", time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)))
	require.Equal(t, "Not A Zone", formatTimezone("Not A Zone", time.Time{}))
	_, err := parseClock("25:99")
	require.Error(t, err)
	d, err := parseClock("9:30")
	require.NoError(t, err)
	require.Equal(t, "09:30:00", compat.FormatTime(d))
}
