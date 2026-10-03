package evaluation

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

const requestDT = "LMS Certificate Request"

var privilegedRoles = []string{common.RoleModerator, common.RoleInstructor, common.RoleEvaluator, common.RoleSystemManager}

func registerRequests(p *platform.Platform) {
	p.Methods.Add("lms.lms.doctype.course_evaluator.course_evaluator.get_schedule", func(c *echo.Context, a compat.Args) (any, error) {
		return getSchedule(common.Ctx(c), p, a.String("course"), a.String("batch"))
	})
	p.Methods.Add("lms.lms.api.get_admin_evals", func(c *echo.Context, a compat.Args) (any, error) {
		return adminEvals(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.cancel_evaluation", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, cancelEvaluation(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.doctype.lms_certificate_request.lms_certificate_request.create_lms_certificate_evaluation", func(c *echo.Context, a compat.Args) (any, error) {
		return createCertificateEvaluation(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.doctype.lms_certificate_request.lms_certificate_request.setup_calendar_event", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, setupCalendarEvent(common.Ctx(c), p, a.String("eval_name"))
	})
	p.Hooks.On(requestDT, hooks.Validate, func(hc *hooks.Ctx) error { return validateRequest(hc.Ctx, p, hc.Actor, hc.Doc) })
	p.Hooks.On(requestDT, hooks.AfterInsert, func(hc *hooks.Ctx) error {
		if !outgoingMailConfigured(hc.Ctx, p) {
			return nil
		}
		return sendRequestNotification(hc.Ctx, p, hc.Doc)
	})
	if p.Periodic != nil {
		p.Periodic("evaluation.schedule_evals", "@hourly", func(ctx context.Context) error { return scheduleEvals(systemCtx(ctx), p) })
		p.Periodic("evaluation.mark_eval_as_completed", "@hourly", func(ctx context.Context) error { return markEvalsCompleted(systemCtx(ctx), p) })
	}
}

func systemCtx(ctx context.Context) context.Context { return model.Sudo(actor.With(ctx, actor.System)) }

// formatMediumDate mirrors frappe.utils.format_date(d, "medium").
func formatMediumDate(t time.Time) string { return t.Format("Jan 2, 2006") }

// formatShortTime mirrors frappe.utils.format_time(t, "short").
func formatShortTime(d time.Duration) string {
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(d).Format("3:04 PM")
}

// validateRequest ports LMSCertificateRequest.validate.
func validateRequest(ctx context.Context, p *platform.Platform, a actor.Actor, d document.Doc) error {
	if !a.HasAnyRole(privilegedRoles...) {
		if m := d.Str("member"); m != "" && m != a.User {
			return compat.Permission("You cannot book an evaluation for another user.")
		}
		d["member"] = a.User
	}
	q := p.Model.DB(ctx)
	if d.Str("evaluator") == "" {
		ev := getEvaluator(ctx, p, d.Str("course"), d.Str("batch_name"))
		d["evaluator"] = nilIfEmpty(ev)
		name, _ := p.Store.Value(ctx, q, "User", ev, "full_name")
		d["evaluator_name"] = name
	}
	date, okDate := dateOf(d["date"])
	start, _ := timeOf(d["start_time"])
	if ev := d.Str("evaluator"); ev != "" && okDate {
		rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "Course Evaluator", Fields: []string{"unavailable_from", "unavailable_to"},
			Filters: store.Eq(map[string]any{"name": ev})})
		if len(rows) > 0 {
			from, okF := dateOf(rows[0]["unavailable_from"])
			to, okT := dateOf(rows[0]["unavailable_to"])
			if okF && okT && !date.Before(from) && !date.After(to) {
				return compat.Validation("The evaluator of this course is unavailable from %s to %s. Please select a date after %s",
					formatMediumDate(from), formatMediumDate(to), formatMediumDate(to))
			}
		}
	}
	if err := validateSlotFree(ctx, p, d); err != nil {
		return err
	}
	if err := validateExistingRequests(ctx, p, d, date, start); err != nil {
		return err
	}
	if b := d.Str("batch_name"); b != "" && okDate {
		end, _ := p.Store.Value(ctx, q, "LMS Batch", b, "evaluation_end_date")
		if e, ok := dateOf(end); ok && date.After(e) {
			return compat.Validation("You cannot schedule evaluations after %s.", formatMediumDate(e))
		}
	}
	d["timezone"] = systemTimezone(ctx, p)
	return nil
}

func validateSlotFree(ctx context.Context, p *platform.Platform, d document.Doc) error {
	n, err := p.Store.Count(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: requestDT, Filters: []store.Filter{
		{Field: "evaluator", Op: "=", Value: d["evaluator"]}, {Field: "date", Op: "=", Value: d["date"]},
		{Field: "status", Op: "!=", Value: "Cancelled"}, {Field: "start_time", Op: "=", Value: d["start_time"]},
		{Field: "member", Op: "!=", Value: d["member"]}}})
	if err != nil {
		return err
	}
	if n > 0 {
		return compat.Validation("The slot is already booked by another participant.")
	}
	return nil
}

func validateExistingRequests(ctx context.Context, p *platform.Platform, d document.Doc, date time.Time, start time.Duration) error {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: requestDT, Fields: []string{"date", "start_time", "course"},
		Filters: []store.Filter{{Field: "member", Op: "=", Value: d["member"]}, {Field: "course", Op: "=", Value: d["course"]},
			{Field: "name", Op: "!=", Value: d.Name()}, {Field: "status", Op: "=", Value: "Upcoming"}}})
	if err != nil {
		return err
	}
	now := nowSystem(ctx, p)
	td, clock := today(ctx, p), sinceMidnight(now)
	for _, r := range rows {
		rd, _ := dateOf(r["date"])
		rs, _ := timeOf(r["start_time"])
		if rd.Equal(date) || td.Before(rd) || (td.Equal(rd) && clock < rs) {
			title, _ := p.Store.Value(ctx, q, "LMS Course", r.Str("course"), "title")
			return compat.Validation("You already have an evaluation on %s at %s for the course %s.",
				formatMediumDate(rd), formatShortTime(rs), document.ToString(title))
		}
	}
	if td.Equal(date) && start < clock {
		return compat.Validation("You cannot schedule evaluations for past slots.")
	}
	return nil
}

// evaluationDisplayTimezone ports utils.get_evaluation_display_timezone.
func evaluationDisplayTimezone(ctx context.Context, p *platform.Platform, course, batch string) string {
	q := p.Model.DB(ctx)
	if batch != "" {
		if tz, _ := p.Store.Value(ctx, q, "LMS Batch", batch, "timezone"); document.ToString(tz) != "" {
			return document.ToString(tz)
		}
	}
	if course != "" {
		rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course", Fields: []string{"paid_certificate", "timezone"},
			Filters: store.Eq(map[string]any{"name": course})})
		if len(rows) > 0 && rows[0].Bool("paid_certificate") && rows[0].Str("timezone") != "" {
			return rows[0].Str("timezone")
		}
	}
	return systemTimezone(ctx, p)
}

func sendRequestNotification(ctx context.Context, p *platform.Platform, d document.Doc) error {
	tz := evaluationDisplayTimezone(ctx, p, d.Str("course"), d.Str("batch_name"))
	date, _ := dateOf(d["date"])
	start, _ := timeOf(d["start_time"])
	local := convertFromSystem(ctx, p, date, start, tz)
	html, err := render("certificate_request_notification", pongo2.Context{
		"course": d.Str("course_title"), "timezone": formatTimezone(tz, local), "date": formatMediumDate(local),
		"member_name": d.Str("member_name"), "start_time": formatShortTime(sinceMidnight(local)), "evaluator": d.Str("evaluator_name")})
	if err != nil {
		return err
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{d.Str("member")}, Cc: []string{d.Str("evaluator")},
		Subject: "Your evaluation slot has been booked", HTML: html})
}

// --- get_schedule ---

type slot struct {
	day        string
	date       time.Time
	start, end time.Duration
}

func getSchedule(ctx context.Context, p *platform.Platform, course, batch string) (any, error) {
	evaluator := getEvaluator(ctx, p, course, batch)
	start := today(ctx, p)
	end := start.AddDate(0, 0, 60)
	q := p.Model.DB(ctx)
	if batch != "" {
		v, _ := p.Store.Value(ctx, q, "LMS Batch", batch, "evaluation_end_date")
		if e, ok := dateOf(v); ok && e.Before(end) {
			end = e
		}
	}
	all, err := allSlots(ctx, p, evaluator, start, end)
	if err != nil {
		return nil, err
	}
	booked, err := p.Store.List(ctx, q, store.ListQuery{Doctype: requestDT, Fields: []string{"start_time", "day", "date"},
		Filters: []store.Filter{{Field: "evaluator", Op: "=", Value: evaluator},
			{Field: "date", Op: "between", Value: []any{compat.FormatDate(start), compat.FormatDate(end)}},
			{Field: "status", Op: "!=", Value: "Cancelled"}}})
	if err != nil {
		return nil, err
	}
	available := all[:0:0]
	for _, s := range all {
		taken := false
		for _, b := range booked {
			bd, _ := dateOf(b["date"])
			bs, _ := timeOf(b["start_time"])
			if bd.Equal(s.date) && bs == s.start {
				taken = true
			}
		}
		if !taken {
			available = append(available, s)
		}
	}
	return groupSlots(ctx, p, available, evaluationDisplayTimezone(ctx, p, course, batch)), nil
}

func allSlots(ctx context.Context, p *platform.Platform, evaluator string, start, end time.Time) ([]slot, error) {
	q := p.Model.DB(ctx)
	sched, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Evaluator Schedule", Fields: []string{"day", "start_time", "end_time"},
		Filters: store.Eq(map[string]any{"parent": evaluator}), OrderBy: "start_time"})
	if err != nil {
		return nil, err
	}
	unavailable := map[time.Time]bool{}
	rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "Course Evaluator", Fields: []string{"unavailable_from", "unavailable_to"},
		Filters: store.Eq(map[string]any{"name": evaluator})})
	if len(rows) > 0 {
		from, okF := dateOf(rows[0]["unavailable_from"])
		to, okT := dateOf(rows[0]["unavailable_to"])
		for d := from; okF && okT && !d.After(to); d = d.AddDate(0, 0, 1) {
			unavailable[d] = true
		}
	}
	now := nowSystem(ctx, p)
	td, clock := today(ctx, p), sinceMidnight(now)
	var out []slot
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if unavailable[d] {
			continue
		}
		day := d.Weekday().String()
		for _, r := range sched {
			if r.Str("day") != day {
				continue
			}
			s, _ := timeOf(r["start_time"])
			e, _ := timeOf(r["end_time"])
			if d.Equal(td) && s < clock {
				continue
			}
			out = append(out, slot{day: day, date: d, start: s, end: e})
		}
	}
	return out, nil
}

func hms(t time.Time) string { return t.Format("15:04:05") }

// groupSlots ports group_slots_by_display_date.
func groupSlots(ctx context.Context, p *platform.Platform, slots []slot, tz string) []map[string]any {
	groups := map[string]map[string]any{}
	for _, s := range slots {
		ds := convertFromSystem(ctx, p, s.date, s.start, tz)
		de := convertFromSystem(ctx, p, s.date, s.end, tz)
		key := ds.Format("2006-01-02")
		g, ok := groups[key]
		if !ok {
			g = map[string]any{"display_date": key, "display_day": ds.Weekday().String(), "display_timezone": tz,
				"display_timezone_label": formatTimezone(tz, ds), "slots": []map[string]any{}}
			groups[key] = g
		}
		g["slots"] = append(g["slots"].([]map[string]any), map[string]any{
			"date": s.date.Format("2006-01-02"), "day": s.day, "start_time": compat.Time(s.start), "end_time": compat.Time(s.end),
			"display_start_time": hms(ds), "display_end_time": hms(de), "display_end_date": de.Format("2006-01-02")})
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
		sl := groups[k]["slots"].([]map[string]any)
		sort.SliceStable(sl, func(i, j int) bool {
			return sl[i]["display_start_time"].(string) < sl[j]["display_start_time"].(string)
		})
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, groups[k])
	}
	return out
}

// --- reads and writes on requests ---

func adminEvals(ctx context.Context, p *platform.Platform) (any, error) {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: requestDT,
		Fields: []string{"name", "date", "start_time", "timezone", "course", "evaluator", "google_meet_link", "member", "member_name"},
		Filters: []store.Filter{{Field: "evaluator", Op: "=", Value: actor.From(ctx).User},
			{Field: "date", Op: ">=", Value: compat.FormatDate(today(ctx, p))}, {Field: "status", Op: "=", Value: "Upcoming"}},
		Limit: 4, OrderBy: "date asc"})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		r["course_title"], _ = p.Store.Value(ctx, q, "LMS Course", r.Str("course"), "title")
	}
	return rows, nil
}

func cancelEvaluation(ctx context.Context, p *platform.Platform, a compat.Args) error {
	var ev document.Doc
	if err := a.JSON("evaluation", &ev); err != nil {
		return err
	}
	user := actor.From(ctx).User
	denied := compat.Permission("You do not have permission to cancel this evaluation.")
	if ev.Str("member") != user {
		return denied
	}
	q := p.Model.DB(ctx)
	n, _ := p.Store.Count(ctx, q, store.ListQuery{Doctype: requestDT, Filters: store.Eq(map[string]any{"name": ev.Name(), "member": user})})
	if n == 0 {
		return denied
	}
	return p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		q := p.Model.DB(ctx)
		if err := p.Store.SetValue(ctx, q, requestDT, ev.Name(), document.Doc{"status": "Cancelled"}); err != nil {
			return err
		}
		parts, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Event Participants", Fields: []string{"parent", "name"},
			Filters: store.Eq(map[string]any{"email": ev.Str("member")})})
		if err != nil {
			return err
		}
		for _, part := range parts {
			info, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Event", Fields: []string{"starts_on", "subject"},
				Filters: store.Eq(map[string]any{"name": part.Str("parent")})})
			if err != nil || len(info) == 0 {
				continue
			}
			starts, _ := dateOf(info[0]["starts_on"])
			if starts.Format("2006-01-02") != ev.Str("date") || !strings.Contains(info[0].Str("subject"), ev.Str("member_name")) {
				continue
			}
			if _, err := q.Exec(ctx, `DELETE FROM communication WHERE reference_doctype = 'Event' AND reference_name = $1`, part.Str("parent")); err != nil {
				return err
			}
			if _, err := q.Exec(ctx, `DELETE FROM event_participants WHERE name = $1`, part.Name()); err != nil {
				return err
			}
			if err := p.Model.Delete(model.Sudo(ctx), "Event", part.Str("parent")); err != nil && !model.IsNotFound(err) {
				return err
			}
		}
		return nil
	})
}

func createCertificateEvaluation(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	act := actor.From(ctx)
	if err := common.OnlyFor(act, common.RoleModerator, common.RoleEvaluator, common.RoleSystemManager); err != nil {
		return nil, err
	}
	target := document.Doc{"doctype": "LMS Certificate Evaluation"}
	if a.Has("target_doc") {
		if err := a.JSON("target_doc", &target); err != nil {
			return nil, err
		}
	}
	target = mapDoc(ctx, p, document.Doc{}, target)
	if !p.Perm.Can(ctx, act, target.Str("doctype"), perm.Create, target) {
		return nil, compat.Permission("Insufficient Permission for %s", target.Str("doctype"))
	}
	src, err := p.Store.Get(ctx, p.Model.DB(ctx), requestDT, a.String("source_name"))
	if err != nil {
		return nil, err
	}
	if !p.Perm.Can(ctx, act, requestDT, perm.Read, src) {
		return nil, compat.Permission("Insufficient Permission for %s", requestDT)
	}
	return mapDoc(ctx, p, src, target), nil
}

func scheduleEvals(ctx context.Context, p *platform.Platform) error {
	if !common.SettingBool(ctx, p, "send_calendar_invite_for_evaluations") {
		return nil
	}
	since := nowSystem(ctx, p).Add(-5 * time.Hour)
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: requestDT, Fields: []string{"name"},
		Filters: []store.Filter{{Field: "creation", Op: ">=", Value: compat.FormatDatetime(time.Date(since.Year(), since.Month(), since.Day(),
			since.Hour(), since.Minute(), since.Second(), 0, time.UTC))},
			{Field: "google_meet_link", Op: "is", Value: "not set"}, {Field: "status", Op: "=", Value: "Upcoming"}}})
	if err != nil {
		return err
	}
	var firstErr error
	for _, r := range rows {
		if err := setupCalendarEvent(ctx, p, r.Name()); err != nil {
			p.Log.Error("schedule_evals", "request", r.Name(), "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func markEvalsCompleted(ctx context.Context, p *platform.Platform) error {
	q := p.Model.DB(ctx)
	td := today(ctx, p)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: requestDT, Fields: []string{"name", "end_time", "date"},
		Filters: []store.Filter{{Field: "status", Op: "=", Value: "Upcoming"}, {Field: "date", Op: "<=", Value: compat.FormatDate(td)}}})
	if err != nil {
		return err
	}
	clock := sinceMidnight(nowSystem(ctx, p))
	for _, r := range rows {
		d, _ := dateOf(r["date"])
		e, _ := timeOf(r["end_time"])
		if d.Before(td) || (d.Equal(td) && e < clock) {
			if err := p.Store.SetValue(ctx, q, requestDT, r.Name(), document.Doc{"status": "Completed"}); err != nil {
				return err
			}
		}
	}
	return nil
}

// setupCalendarEvent ports lms_certificate_request.setup_calendar_event.
func setupCalendarEvent(ctx context.Context, p *platform.Platform, name string) error {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: requestDT,
		Fields:  []string{"name", "member", "member_name", "evaluator", "date", "start_time", "end_time"},
		Filters: store.Eq(map[string]any{"name": name})})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return compat.NotFound("%s %s not found", requestDT, name)
	}
	ev := rows[0]
	a := actor.From(ctx)
	if ev.Str("member") != a.User && !a.HasAnyRole(common.RoleModerator, common.RoleEvaluator) {
		return compat.Permission("You do not have permission to set up calendar events for this evaluation.")
	}
	cal, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Google Calendar", Fields: []string{"name"},
		Filters: store.Eq(map[string]any{"user": ev.Str("evaluator"), "enable": 1}), Limit: 1})
	if err != nil || len(cal) == 0 {
		return err
	}
	date, _ := dateOf(ev["date"])
	start, _ := timeOf(ev["start_time"])
	end, _ := timeOf(ev["end_time"])
	participants := []document.Doc{}
	for _, u := range []string{ev.Str("member"), ev.Str("evaluator")} {
		var contact any
		if _, err := p.Store.Meta("Contact"); err == nil {
			rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "Contact", Fields: []string{"name"}, Filters: store.Eq(map[string]any{"email_id": u}), Limit: 1})
			if len(rows) > 0 {
				contact = rows[0].Name()
			}
		}
		participants = append(participants, document.Doc{"reference_doctype": "Contact", "reference_docname": contact, "email": u})
	}
	event, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "Event",
		"subject":                   fmt.Sprintf("Evaluation of %s", ev.Str("member_name")),
		"starts_on":                 compat.FormatDatetime(wallClock(date, start, time.UTC)),
		"ends_on":                   compat.FormatDatetime(wallClock(date, end, time.UTC)),
		"event_participants":        participants,
		"sync_with_google_calendar": 1, "add_video_conferencing": 1, "google_calendar": cal[0].Name()})
	if err != nil {
		return err
	}
	link, eventID, err := pushEventToGoogle(ctx, p, cal[0].Name(), event, []string{ev.Str("member"), ev.Str("evaluator")})
	if err != nil {
		return err
	}
	if err := p.Store.SetValue(ctx, q, "Event", event.Name(), document.Doc{"google_calendar_event_id": eventID, "google_meet_link": link}); err != nil {
		return err
	}
	return p.Store.SetValue(ctx, q, requestDT, name, document.Doc{"google_meet_link": nilIfEmpty(link)})
}
