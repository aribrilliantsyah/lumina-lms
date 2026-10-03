package evaluation

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/platform"
)

type pgxTx = pgx.Tx

// Google endpoints; variables so tests can point them at a fake server.
var (
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	googleCalendarAPI = "https://www.googleapis.com/calendar/v3"
	httpClient        = &http.Client{Timeout: 30 * time.Second}
)

const (
	googleCalendarScope = "https://www.googleapis.com/auth/calendar"
	oauthCallbackPath   = "/api/method/frappe.integrations.doctype.google_calendar.google_calendar.google_callback"
)

func registerGoogle(p *platform.Platform) {
	p.Methods.Add("frappe.integrations.doctype.google_calendar.google_calendar.authorize_access", func(c *echo.Context, a compat.Args) (any, error) {
		return authorizeAccess(c, p, a)
	})
}

type googleSettings struct{ clientID, secret string }

func loadGoogleSettings(ctx context.Context, p *platform.Platform) (googleSettings, error) {
	q := p.Model.DB(ctx)
	enabled, _ := p.Store.SingleValue(ctx, q, "Google Settings", "enable")
	if !compat.Truthy(enabled) {
		return googleSettings{}, compat.Validation("Google Integration is disabled.")
	}
	id, _ := p.Store.SingleValue(ctx, q, "Google Settings", "client_id")
	secret, _ := p.Store.SingleValue(ctx, q, "Google Settings", "client_secret")
	gs := googleSettings{clientID: document.ToString(id), secret: document.ToString(secret)}
	if gs.clientID == "" || gs.secret == "" {
		return gs, compat.Validation("Please set Client ID and Client Secret in Google Settings.")
	}
	return gs, nil
}

// requestOrigin ports get_request_site_address(True).
func requestOrigin(c *echo.Context) string {
	r := c.Request()
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if fp := r.Header.Get("X-Forwarded-Proto"); fp != "" {
		scheme = fp
	}
	return scheme + "://" + r.Host
}

// calendarWritable: the calendar's own user or a System Manager (check_permission("write")).
func calendarWritable(a actor.Actor, cal document.Doc) bool {
	return a.IsSystemManager() || (cal.Str("user") == a.User && !a.IsGuest())
}

func authorizeAccess(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	gs, err := loadGoogleSettings(ctx, p)
	if err != nil {
		return nil, err
	}
	cal, err := p.Store.Get(ctx, p.Model.DB(ctx), "Google Calendar", a.String("g_calendar"))
	if err != nil {
		return nil, err
	}
	if !calendarWritable(actor.From(ctx), cal) {
		return nil, compat.Permission("No permission for Google Calendar")
	}
	redirect := requestOrigin(c) + oauthCallbackPath
	if cal.Str("authorization_code") == "" || a.Bool("reauthorize") {
		q := url.Values{"access_type": {"offline"}, "response_type": {"code"}, "prompt": {"consent"},
			"client_id": {gs.clientID}, "include_granted_scopes": {"true"}, "scope": {googleCalendarScope},
			"redirect_uri": {redirect}, "state": {cal.Name()}}
		return map[string]any{"url": googleAuthURL + "?" + q.Encode()}, nil
	}
	if err := exchangeCode(ctx, p, gs, cal, redirect); err != nil {
		return nil, err
	}
	return map[string]any{"url": calendarDoneURL(p, cal)}, nil
}

func calendarDoneURL(p *platform.Platform, cal document.Doc) string {
	return common.LMSRoute(p, "user/"+url.PathEscape(cal.Str("user")))
}

// exchangeCode trades the stored authorization code for a refresh token.
func exchangeCode(ctx context.Context, p *platform.Platform, gs googleSettings, cal document.Doc, redirect string) error {
	form := url.Values{"code": {cal.Str("authorization_code")}, "client_id": {gs.clientID}, "client_secret": {gs.secret},
		"redirect_uri": {redirect}, "grant_type": {"authorization_code"}}
	tok, err := postToken(ctx, form)
	if err != nil {
		return err
	}
	vals := document.Doc{"authorization_code": cal.Str("authorization_code")}
	if tok.RefreshToken != "" {
		vals["refresh_token"] = tok.RefreshToken
	}
	return p.Store.SetValue(ctx, p.Model.DB(ctx), "Google Calendar", cal.Name(), vals)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func postToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	var tok tokenResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tok, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return tok, compat.Validation("Google Calendar - could not reach Google: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &tok) != nil {
		return tok, compat.Validation("Google Calendar - Something went wrong during the token generation: %s", string(body))
	}
	return tok, nil
}

// googleCallback ports google_callback: store the code, fetch the refresh token, go back to the profile.
func googleCallback(p *platform.Platform) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := common.Ctx(c)
		a := actor.From(ctx)
		if a.IsGuest() {
			return compat.WriteError(c, compat.Authentication("Not permitted"), p.Cfg.Dev)
		}
		if e := c.QueryParam("error"); e != "" {
			return compat.WriteError(c, compat.Validation("Google Calendar authorization failed: %s", e), p.Cfg.Dev)
		}
		cal, err := p.Store.Get(ctx, p.Model.DB(ctx), "Google Calendar", c.QueryParam("state"))
		if err != nil {
			return compat.WriteError(c, err, p.Cfg.Dev)
		}
		if !calendarWritable(a, cal) {
			return compat.WriteError(c, compat.Permission("No permission for Google Calendar"), p.Cfg.Dev)
		}
		gs, err := loadGoogleSettings(ctx, p)
		if err != nil {
			return compat.WriteError(c, err, p.Cfg.Dev)
		}
		cal["authorization_code"] = c.QueryParam("code")
		if err := exchangeCode(ctx, p, gs, cal, requestOrigin(c)+oauthCallbackPath); err != nil {
			return compat.WriteError(c, err, p.Cfg.Dev)
		}
		return c.Redirect(http.StatusFound, calendarDoneURL(p, cal))
	}
}

func googleAccessToken(ctx context.Context, p *platform.Platform, cal document.Doc) (string, error) {
	gs, err := loadGoogleSettings(ctx, p)
	if err != nil {
		return "", err
	}
	if cal.Str("refresh_token") == "" {
		return "", compat.Validation("Google Calendar - Could not generate Access Token for Google Calendar %s. Authorize the calendar first.", cal.Name())
	}
	tok, err := postToken(ctx, url.Values{"client_id": {gs.clientID}, "client_secret": {gs.secret},
		"refresh_token": {cal.Str("refresh_token")}, "grant_type": {"refresh_token"}})
	if err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", compat.Validation("Google Calendar - Could not generate Access Token for Google Calendar %s.", cal.Name())
	}
	return tok.AccessToken, nil
}

// pushEventToGoogle inserts event into the calendar with a Meet link; returns (meet link, event id).
func pushEventToGoogle(ctx context.Context, p *platform.Platform, calendar string, event document.Doc, attendees []string) (string, string, error) {
	cal, err := p.Store.Get(ctx, p.Model.DB(ctx), "Google Calendar", calendar)
	if err != nil {
		return "", "", err
	}
	token, err := googleAccessToken(ctx, p, cal)
	if err != nil {
		return "", "", err
	}
	start, _ := compat.ParseDatetime(event.Str("starts_on"))
	end, _ := compat.ParseDatetime(event.Str("ends_on"))
	tz := systemTimezone(ctx, p)
	att := []map[string]any{}
	for _, a := range attendees {
		if strings.Contains(a, "@") {
			att = append(att, map[string]any{"email": a})
		}
	}
	body := map[string]any{
		"summary": event.Str("subject"), "description": event.Str("description"), "attendees": att,
		"start": map[string]any{"dateTime": start.Format("2006-01-02T15:04:05"), "timeZone": tz},
		"end":   map[string]any{"dateTime": end.Format("2006-01-02T15:04:05"), "timeZone": tz},
		"conferenceData": map[string]any{"createRequest": map[string]any{
			"requestId": event.Name(), "conferenceSolutionKey": map[string]any{"type": "hangoutsMeet"}}},
	}
	id := cal.Str("google_calendar_id")
	if id == "" {
		id = "primary"
	}
	u := googleCalendarAPI + "/calendars/" + url.PathEscape(id) + "/events?sendUpdates=all&conferenceDataVersion=1"
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", compat.Validation("Google Calendar - could not reach Google: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return "", "", compat.Validation("Google Calendar - Could not insert event in Google Calendar %s, error code %d.", calendar, resp.StatusCode)
	}
	var out struct {
		ID          string `json:"id"`
		HangoutLink string `json:"hangoutLink"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.HangoutLink, out.ID, nil
}
