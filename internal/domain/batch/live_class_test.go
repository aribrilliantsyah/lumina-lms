package batch_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/batch"
)

func fakeProviders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/zoom/oauth/token"):
			require.True(t, strings.HasPrefix(r.Header.Get("Authorization"), "Basic "))
			_, _ = w.Write([]byte(`{"access_token":"zt"}`))
		case r.URL.Path == "/zoom/v2/users/me/meetings":
			require.Equal(t, "Bearer zt", r.Header.Get("Authorization"))
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "none", body["settings"].(map[string]any)["auto_recording"])
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":123,"uuid":"u/1==","start_url":"https://zoom/s","join_url":"https://zoom/j","password":"pw"}`))
		case strings.HasPrefix(r.URL.Path, "/zoom/v2/past_meetings/"):
			_, _ = w.Write([]byte(`{"participants":[{"user_email":"zl-stu@example.com","join_time":"2026-01-01T10:00:00Z","leave_time":"2026-01-01T10:30:00Z","duration":1800}]}`))
		case r.URL.Path == "/google/token":
			_, _ = w.Write([]byte(`{"access_token":"gt"}`))
		case strings.HasPrefix(r.URL.Path, "/google/calendar/v3/calendars/"):
			require.Equal(t, "Bearer gt", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"id":"gev1","hangoutLink":"https://meet.google.com/abc"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(batch.SetEndpoints(srv.URL))
}

func TestLiveClassProviders(t *testing.T) {
	fakeProviders(t)
	env := newEnv(t)
	instr := env.User(t, "zl-inst@example.com", "Batch Evaluator")
	student := env.User(t, "zl-stu@example.com", "LMS Student")
	course := mkCourse(t, env, instr)
	b := mkBatch(t, env, course, instr, instr, document.Doc{"allow_self_enrollment": 1})
	env.Login(t, student).Call(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": b}, nil)

	_, err := env.P.Model.Update(env.Ctx, "Google Settings", "Google Settings", document.Doc{"enable": 1, "client_id": "cid", "client_secret": "cs"})
	require.NoError(t, err)
	cal := env.Insert(t, document.Doc{"doctype": "Google Calendar", "calendar_name": "inst-cal", "user": instr, "enable": 1, "refresh_token": "rt"}).Name()
	env.Insert(t, document.Doc{"doctype": "LMS Zoom Settings", "account_name": "zoom1", "enabled": 1,
		"account_id": "acc", "client_id": "zc", "client_secret": "zs", "member": instr})
	env.Insert(t, document.Doc{"doctype": "LMS Google Meet Settings", "account_name": "meet1", "enabled": 1, "google_calendar": cal, "member": instr})
	cl := env.Login(t, instr)
	args := map[string]any{"batch_name": b, "title": "Zoom Class", "duration": 45, "date": today(),
		"time": "10:00:00", "timezone": "Asia/Kolkata", "auto_recording": "No Recording"}

	t.Run("zoom not configured", func(t *testing.T) {
		env.Insert(t, document.Doc{"doctype": "LMS Zoom Settings", "account_name": "zoom-off", "enabled": 0, "member": instr,
			"account_id": "a", "client_id": "c", "client_secret": "s"})
		a := map[string]any{"zoom_account": "zoom-off"}
		for k, v := range args {
			a[k] = v
		}
		cl.Fail(t, "lms.lms.doctype.lms_batch.lms_batch.create_live_class", a, "ValidationError")
	})

	t.Run("zoom", func(t *testing.T) {
		a := map[string]any{"zoom_account": "zoom1"}
		for k, v := range args {
			a[k] = v
		}
		var out map[string]any
		cl.Call(t, "lms.lms.doctype.lms_batch.lms_batch.create_live_class", a, &out)
		require.Equal(t, "https://zoom/j", out["join_url"])
		require.Equal(t, "123", out["meeting_id"])
		lc := env.Get(t, "LMS Live Class", out["name"].(string))
		require.NotEmpty(t, lc.Str("event"))
		ev := env.Get(t, "Event", lc.Str("event"))
		require.Equal(t, "Live Class on Zoom Class", ev.Str("subject"))
		require.Equal(t, "gev1", ev.Str("google_calendar_event_id"))
		require.Len(t, ev.Children("event_participants"), 2)

		require.NoError(t, batch.RunUpdateAttendance(env.Ctx, env.P))
		require.EqualValues(t, 1, env.Get(t, "LMS Live Class", lc.Name()).Int("attendees"))
		var dur int
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT duration FROM lms_live_class_participant WHERE live_class = $1`, lc.Name()).Scan(&dur))
		require.Equal(t, 30, dur)

		_, err := env.P.Model.Update(env.Ctx, "LMS Live Class", lc.Name(), document.Doc{"title": "Renamed"})
		require.NoError(t, err)
		require.Equal(t, "Live Class on Renamed", env.Get(t, "Event", lc.Str("event")).Str("subject"))
	})

	t.Run("google meet", func(t *testing.T) {
		a := map[string]any{"google_meet_account": "meet1"}
		for k, v := range args {
			a[k] = v
		}
		var out map[string]any
		cl.Call(t, "lms.lms.doctype.lms_batch.lms_batch.create_google_meet_live_class", a, &out)
		lc := env.Get(t, "LMS Live Class", out["name"].(string))
		require.Equal(t, "https://meet.google.com/abc", lc.Str("join_url"))
		require.Equal(t, "Google Meet", lc.Str("conferencing_provider"))
	})

	t.Run("daily reminders", func(t *testing.T) {
		before := len(env.Mail.Sent)
		require.NoError(t, batch.RunDailyReminders(env.Ctx, env.P))
		var subjects []string
		for _, m := range env.Mail.Sent[before:] {
			subjects = append(subjects, m.Subject)
			require.Equal(t, []string{student}, m.To)
		}
		require.Contains(t, subjects, "Your class on Renamed is today")
	})

	t.Run("batch start reminder", func(t *testing.T) {
		tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
		b2 := mkBatch(t, env, course, instr, instr, document.Doc{"allow_self_enrollment": 1, "start_date": tomorrow, "show_live_class": 1})
		env.Login(t, student).Call(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": b2}, nil)
		before := len(env.Mail.Sent)
		require.NoError(t, batch.RunDailyReminders(env.Ctx, env.P))
		found := false
		for _, m := range env.Mail.Sent[before:] {
			if strings.HasPrefix(m.Subject, "Your batch ") && strings.HasSuffix(m.Subject, " is starting tomorrow") {
				found = true
				require.Contains(t, m.HTML, "/lms/batches/"+b2)
			}
		}
		require.True(t, found)
	})
}
