package batch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// External endpoints; variables so tests can point them at a fake server.
var (
	zoomOAuthURL      = "https://zoom.us/oauth/token"
	zoomAPIURL        = "https://api.zoom.us/v2"
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	googleCalendarAPI = "https://www.googleapis.com/calendar/v3"
	httpClient        = &http.Client{Timeout: 30 * time.Second}
)

func registerLiveClass(p *platform.Platform) {
	p.Methods.Add("lms.lms.doctype.lms_batch.lms_batch.create_live_class", func(c *echo.Context, a compat.Args) (any, error) {
		return createLiveClass(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.doctype.lms_batch.lms_batch.create_google_meet_live_class", func(c *echo.Context, a compat.Args) (any, error) {
		return createGoogleMeetLiveClass(common.Ctx(c), p, a)
	})
	p.Hooks.On("LMS Live Class", hooks.AfterInsert, func(hc *hooks.Ctx) error { return createCalendarEvent(p, hc) })
	p.Hooks.On("LMS Live Class", hooks.OnUpdate, func(hc *hooks.Ctx) error { return updateLinkedEvent(p, hc) })
	p.Hooks.On("LMS Live Class", hooks.AfterDelete, func(hc *hooks.Ctx) error {
		if ev := hc.Doc.Str("event"); ev != "" {
			if dt, err := p.Store.Meta("Event"); err == nil {
				return p.Store.ForceDelete(hc.Ctx, hc.Tx, dt, ev)
			}
		}
		return nil
	})
	p.Periodic("lms_live_class.update_attendance", "@hourly", func(ctx context.Context) error { return updateAttendance(ctx, p) })
	p.Periodic("lms_live_class.send_live_class_reminder", "@daily", func(ctx context.Context) error { return sendLiveClassReminder(ctx, p) })
	p.Periodic("lms_batch.send_batch_start_reminder", "@daily", func(ctx context.Context) error { return sendBatchStartReminder(ctx, p) })
}

func refuseLiveClassCreate(ctx context.Context, p *platform.Platform, batch string) error {
	a := actor.From(ctx)
	if !access.CanAuthorBatch(ctx, p.Model.DB(ctx), batch, a.User) || !p.Perm.CanDoctype(a, "LMS Live Class", perm.Create) {
		return compat.Permission("You do not have permission to create a live class for this batch.")
	}
	return nil
}

// createLiveClass ports lms_batch.create_live_class (Zoom).
func createLiveClass(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	batch := a.String("batch_name")
	// Checked before any Zoom call so an unauthorised request never books a meeting.
	if err := refuseLiveClassCreate(ctx, p, batch); err != nil {
		return nil, err
	}
	title, date, clock := a.String("title"), a.String("date"), a.String("time")
	duration := a.Int("duration", 0)
	autoRec := a.String("auto_recording")
	rec := strings.ToLower(autoRec)
	if autoRec == "No Recording" {
		rec = "none"
	}
	start, err := compat.ParseDatetime(date + " " + clock)
	if err != nil {
		return nil, compat.Validation("Invalid date or time")
	}
	payload := map[string]any{
		"topic":      title,
		"start_time": start.Format("2006-01-02T15:04:05") + time.Now().In(systemTimezone(ctx, p)).Format("-0700"),
		"duration":   duration,
		"agenda":     a.StringPtr("description"),
		"timezone":   a.String("timezone"),
		"settings":   map[string]any{"private_meeting": true, "auto_recording": rec},
	}
	token, err := zoomAccessToken(ctx, p, a.String("zoom_account"))
	if err != nil {
		return nil, err
	}
	status, body, err := doJSON(ctx, http.MethodPost, zoomAPIURL+"/users/me/meetings", "Bearer "+token, payload)
	if err != nil {
		return nil, err
	}
	if status != http.StatusCreated {
		return nil, compat.Validation("Error creating live class. Please try again. %s", string(body))
	}
	var data map[string]any
	_ = json.Unmarshal(body, &data)
	doc := document.Doc{
		"doctype": "LMS Live Class", "start_url": data["start_url"], "join_url": data["join_url"],
		"meeting_id": document.ToString(data["id"]), "uuid": data["uuid"], "title": title,
		"host": actor.From(ctx).User, "date": date, "time": clock, "duration": duration,
		"timezone": a.String("timezone"), "batch_name": batch, "password": data["password"],
		"description": a.StringPtr("description"), "auto_recording": autoRec, "zoom_account": a.String("zoom_account"),
	}
	return insertLiveClass(ctx, p, doc)
}

// createGoogleMeetLiveClass ports lms_batch.create_google_meet_live_class.
func createGoogleMeetLiveClass(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	batch := a.String("batch_name")
	if err := refuseLiveClassCreate(ctx, p, batch); err != nil {
		return nil, err
	}
	acc := a.String("google_meet_account")
	gm, err := p.Store.Get(ctx, p.Model.DB(ctx), "LMS Google Meet Settings", acc)
	if err != nil {
		return nil, err
	}
	if !gm.Bool("enabled") {
		return nil, compat.Validation("Please enable the Google Meet account to use this feature.")
	}
	if gm.Str("google_calendar") == "" {
		return nil, compat.Validation("The Google Meet account does not have a Google Calendar configured. Please set up a Google Calendar first.")
	}
	doc := document.Doc{
		"doctype": "LMS Live Class", "title": a.String("title"), "host": actor.From(ctx).User,
		"date": a.String("date"), "time": a.String("time"), "duration": a.Int("duration", 0),
		"timezone": a.String("timezone"), "description": a.StringPtr("description"), "batch_name": batch,
		"conferencing_provider": "Google Meet", "google_meet_account": acc,
	}
	return insertLiveClass(ctx, p, doc)
}

func insertLiveClass(ctx context.Context, p *platform.Platform, doc document.Doc) (any, error) {
	saved, err := p.Model.Insert(ctx, doc)
	if err != nil {
		return nil, err
	}
	// after_insert writes start/join urls and event with db.set_value; the
	// returned Python doc is the in-memory one, which does not carry them.
	if pw := saved.Str("password"); pw != "" {
		saved["password"] = strings.Repeat("*", len(pw))
	}
	saved["doctype"] = "LMS Live Class"
	return saved, nil
}

// zoomAccessToken ports lms_batch.authenticate (server-to-server OAuth).
func zoomAccessToken(ctx context.Context, p *platform.Platform, account string) (string, error) {
	if account == "" {
		return "", compat.Validation("Please select a Zoom account for this batch.")
	}
	zoom, err := p.Store.Get(ctx, p.Model.DB(ctx), "LMS Zoom Settings", account)
	if err != nil {
		return "", err
	}
	if !zoom.Bool("enabled") {
		return "", compat.Validation("Please enable the zoom account to use this feature.")
	}
	if zoom.Str("account_id") == "" || zoom.Str("client_id") == "" || zoom.Str("client_secret") == "" {
		return "", compat.Validation("Zoom account %s is not configured: account ID, client ID and client secret are required.", account)
	}
	basic := base64.StdEncoding.EncodeToString([]byte(zoom.Str("client_id") + ":" + zoom.Str("client_secret")))
	u := zoomOAuthURL + "?grant_type=account_credentials&account_id=" + url.QueryEscape(zoom.Str("account_id"))
	status, body, err := doJSON(ctx, http.MethodPost, u, "Basic "+basic, nil)
	if err != nil {
		return "", err
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" {
		return "", compat.Validation("Could not authenticate with Zoom: %s", string(body))
	}
	return tok.AccessToken, nil
}

// doJSON performs an HTTP request with an optional JSON body.
func doJSON(ctx context.Context, method, u, authorization string, payload any) (int, []byte, error) {
	var rd io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, compat.Validation("Request to %s failed: %v", req.URL.Host, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body, nil
}

// liveClassStart returns the start instant of a live class doc.
func liveClassStart(d document.Doc) time.Time {
	day, _ := toTime(d["date"])
	clock, _ := timeOf(d["time"])
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC).Add(clock)
}

// buildEventDescription ports LMSLiveClass.build_event_description.
func buildEventDescription(d document.Doc) string {
	s := fmt.Sprintf("A Live Class has been scheduled on %s at %s.", formatDate(d["date"], "medium"), formatClock(d["time"], true))
	if j := d.Str("join_url"); j != "" {
		s += fmt.Sprintf(" Click on this link to join. %s. \n\n", j)
	}
	if desc := d.Str("description"); desc != "" {
		s += desc
	}
	return s
}

// createCalendarEvent ports LMSLiveClass.create_calendar_event.
func createCalendarEvent(p *platform.Platform, hc *hooks.Ctx) error {
	ctx, d := hc.Ctx, hc.Doc
	q := p.Model.DB(ctx)
	var calendar string
	if d.Str("conferencing_provider") == "Google Meet" {
		v, _ := p.Store.Value(ctx, q, "LMS Google Meet Settings", d.Str("google_meet_account"), "google_calendar")
		calendar = document.ToString(v)
	} else {
		rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "Google Calendar", Fields: []string{"name"},
			Filters: store.Eq(map[string]any{"user": hc.Actor.User, "enable": 1}), Limit: 1})
		if len(rows) > 0 {
			calendar = rows[0].Name()
		}
	}
	if calendar == "" {
		return compat.Validation("No calendar is configured for the conferencing provider. Please set up a calendar to create events.")
	}
	start := liveClassStart(d)
	participants := liveClassParticipants(ctx, p, d.Str("batch_name"), hc.Actor.User)
	rows := make([]document.Doc, 0, len(participants))
	for _, u := range participants {
		rows = append(rows, document.Doc{"reference_doctype": "User", "reference_docname": u, "email": u})
	}
	event, err := p.Model.Insert(model.Sudo(ctx), document.Doc{
		"doctype": "Event", "subject": "Live Class on " + d.Str("title"), "event_type": "Public",
		"starts_on": compat.FormatDatetime(start), "ends_on": compat.FormatDatetime(start.Add(time.Duration(d.Int("duration")) * time.Minute)),
		"sync_with_google_calendar": 1, "google_calendar": calendar, "description": buildEventDescription(d),
		"add_video_conferencing": boolInt(d.Str("conferencing_provider") == "Google Meet"),
		"event_participants":     rows,
	})
	if err != nil {
		return err
	}
	if err := p.Store.SetValue(ctx, q, "LMS Live Class", d.Name(), document.Doc{"event": event.Name()}); err != nil {
		return err
	}
	link, eventID, err := pushEventToGoogle(ctx, p, calendar, event, participants)
	if err != nil {
		return err
	}
	if err := p.Store.SetValue(ctx, q, "Event", event.Name(), document.Doc{"google_calendar_event_id": eventID, "google_meet_link": link}); err != nil {
		return err
	}
	if d.Str("conferencing_provider") == "Google Meet" && link != "" {
		return p.Store.SetValue(ctx, q, "LMS Live Class", d.Name(), document.Doc{"start_url": link, "join_url": link})
	}
	return nil
}

// systemTimezone is System Settings.time_zone (Frappe's site timezone).
func systemTimezone(ctx context.Context, p *platform.Platform) *time.Location {
	v, _ := p.Store.SingleValue(ctx, p.Model.DB(ctx), "System Settings", "time_zone")
	if loc, err := time.LoadLocation(document.ToString(v)); err == nil && document.ToString(v) != "" {
		return loc
	}
	return time.UTC
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// liveClassParticipants ports LMSLiveClass.get_participants.
func liveClassParticipants(ctx context.Context, p *platform.Platform, batch, user string) []string {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT member FROM lms_batch_enrollment WHERE batch = $1 AND member IS NOT NULL
		UNION SELECT instructor FROM course_instructor WHERE parenttype = 'LMS Batch' AND parent = $1 AND instructor IS NOT NULL`, batch)
	set := map[string]bool{user: true}
	out := []string{user}
	if err == nil {
		for rows.Next() {
			var u string
			if rows.Scan(&u) == nil && !set[u] {
				set[u] = true
				out = append(out, u)
			}
		}
		rows.Close()
	}
	return out
}

// googleAccessToken exchanges the calendar's refresh token (Frappe Google Calendar integration).
func googleAccessToken(ctx context.Context, p *platform.Platform, cal document.Doc) (string, error) {
	q := p.Model.DB(ctx)
	enabled, _ := p.Store.SingleValue(ctx, q, "Google Settings", "enable")
	if !compat.Truthy(enabled) {
		return "", compat.Validation("Google Integration is disabled.")
	}
	clientID, _ := p.Store.SingleValue(ctx, q, "Google Settings", "client_id")
	secret, _ := p.Store.SingleValue(ctx, q, "Google Settings", "client_secret")
	if document.ToString(clientID) == "" || document.ToString(secret) == "" || cal.Str("refresh_token") == "" {
		return "", compat.Validation("Google Calendar - Could not generate Access Token for Google Calendar %s. Authorize the calendar first.", cal.Name())
	}
	form := url.Values{"client_id": {document.ToString(clientID)}, "client_secret": {document.ToString(secret)},
		"refresh_token": {cal.Str("refresh_token")}, "grant_type": {"refresh_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", compat.Validation("Google Calendar - could not reach Google: %v", err)
	}
	defer resp.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &tok) != nil || tok.AccessToken == "" {
		return "", compat.Validation("Google Calendar - Could not generate Access Token: %s", string(body))
	}
	return tok.AccessToken, nil
}

// pushEventToGoogle inserts the event in Google Calendar (with a Meet link when
// requested) and returns the Meet link and Google event id.
func pushEventToGoogle(ctx context.Context, p *platform.Platform, calendar string, event document.Doc, attendees []string) (string, string, error) {
	cal, err := p.Store.Get(ctx, p.Model.DB(ctx), "Google Calendar", calendar)
	if err != nil {
		return "", "", err
	}
	token, err := googleAccessToken(ctx, p, cal)
	if err != nil {
		return "", "", err
	}
	start, _ := toTime(event["starts_on"])
	end, _ := toTime(event["ends_on"])
	tz := systemTimezone(ctx, p).String()
	body := map[string]any{
		"summary": event.Str("subject"), "description": event.Str("description"),
		"start": map[string]any{"dateTime": start.Format("2006-01-02T15:04:05"), "timeZone": tz},
		"end":   map[string]any{"dateTime": end.Format("2006-01-02T15:04:05"), "timeZone": tz},
	}
	var att []map[string]any
	for _, a := range attendees {
		if strings.Contains(a, "@") {
			att = append(att, map[string]any{"email": a})
		}
	}
	body["attendees"] = att
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(calendarID(cal)) + "/events?sendUpdates=all"
	if event.Bool("add_video_conferencing") {
		body["conferenceData"] = map[string]any{"createRequest": map[string]any{
			"requestId": event.Name(), "conferenceSolutionKey": map[string]any{"type": "hangoutsMeet"}}}
		u += "&conferenceDataVersion=1"
	}
	status, resp, err := doJSON(ctx, http.MethodPost, u, "Bearer "+token, body)
	if err != nil {
		return "", "", err
	}
	if status/100 != 2 {
		return "", "", compat.Validation("Google Calendar - Could not insert event in Google Calendar %s, error code %d.", calendar, status)
	}
	var out struct {
		ID          string `json:"id"`
		HangoutLink string `json:"hangoutLink"`
	}
	_ = json.Unmarshal(resp, &out)
	return out.HangoutLink, out.ID, nil
}

func calendarID(cal document.Doc) string {
	if id := cal.Str("google_calendar_id"); id != "" {
		return id
	}
	return "primary"
}

// updateLinkedEvent ports LMSLiveClass.on_update / _update_linked_event.
func updateLinkedEvent(p *platform.Platform, hc *hooks.Ctx) error {
	if hc.Old == nil || hc.Doc.Str("event") == "" {
		return nil
	}
	changed := false
	for _, f := range []string{"date", "time", "duration", "title"} {
		if document.ToString(hc.Doc[f]) != document.ToString(hc.Old[f]) {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	start := liveClassStart(hc.Doc)
	_, err := p.Model.Update(model.Sudo(hc.Ctx), "Event", hc.Doc.Str("event"), document.Doc{
		"subject":     "Live Class on " + hc.Doc.Str("title"),
		"starts_on":   compat.FormatDatetime(start),
		"ends_on":     compat.FormatDatetime(start.Add(time.Duration(hc.Doc.Int("duration")) * time.Minute)),
		"description": buildEventDescription(hc.Doc),
	})
	return err
}

// updateAttendance ports lms_live_class.update_attendance (hourly).
func updateAttendance(ctx context.Context, p *platform.Platform) error {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT name, uuid, coalesce(zoom_account, '') FROM lms_live_class
		WHERE coalesce(uuid, '') <> '' AND coalesce(attendees, 0) = 0 AND conferencing_provider IS DISTINCT FROM 'Google Meet'`)
	if err != nil {
		return err
	}
	type lc struct{ name, uuid, account string }
	var classes []lc
	for rows.Next() {
		var c lc
		if rows.Scan(&c.name, &c.uuid, &c.account) == nil {
			classes = append(classes, c)
		}
	}
	rows.Close()
	for _, c := range classes {
		participants, err := zoomAttendance(ctx, p, c.account, c.name, c.uuid)
		if err != nil {
			return err
		}
		for _, pt := range participants {
			doc := document.Doc{"doctype": "LMS Live Class Participant", "live_class": c.name,
				"member": pt["user_email"], "duration": document.ToInt(pt["duration"]) / 60}
			if t, err := time.Parse(time.RFC3339, document.ToString(pt["join_time"])); err == nil {
				doc["joined_at"] = compat.FormatDatetime(t)
			}
			if t, err := time.Parse(time.RFC3339, document.ToString(pt["leave_time"])); err == nil {
				doc["left_at"] = compat.FormatDatetime(t)
			}
			if _, err := p.Model.Insert(model.Sudo(ctx), doc); err != nil {
				return err
			}
		}
		if err := p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Live Class", c.name, document.Doc{"attendees": len(participants)}); err != nil {
			return err
		}
	}
	return nil
}

func zoomAttendance(ctx context.Context, p *platform.Platform, account, name, uuid string) ([]map[string]any, error) {
	token, err := zoomAccessToken(ctx, p, account)
	if err != nil {
		return nil, err
	}
	status, body, err := doJSON(ctx, http.MethodGet, zoomAPIURL+"/past_meetings/"+url.PathEscape(uuid)+"/participants", "Bearer "+token, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, compat.Validation("Failed to fetch attendance data from Zoom for class %s: %s", name, string(body))
	}
	var data struct {
		Participants []map[string]any `json:"participants"`
	}
	_ = json.Unmarshal(body, &data)
	return data.Participants, nil
}
