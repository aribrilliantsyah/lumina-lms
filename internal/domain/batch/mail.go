package batch

import (
	"context"
	"embed"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flosch/pongo2/v6"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/domain/notify"
	"lms/internal/platform"
	"lms/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

// render renders one embedded email template with pongo2.
func render(name string, args pongo2.Context) (string, error) {
	src, err := templateFS.ReadFile("templates/" + name + ".html")
	if err != nil {
		return "", err
	}
	tpl, err := pongo2.FromBytes(src)
	if err != nil {
		return "", err
	}
	return tpl.Execute(args)
}

// toTime converts a stored Date/Datetime/string into a time.Time.
func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case compat.Date:
		return time.Time(x), true
	case compat.Datetime:
		return time.Time(x), true
	case time.Time:
		return x, true
	}
	s := document.ToString(v)
	if s == "" {
		return time.Time{}, false
	}
	t, err := compat.ParseDatetime(s)
	return t, err == nil
}

// formatDate mirrors frappe.utils.format_date for the Babel styles the templates use.
func formatDate(v any, style string) string {
	t, ok := toTime(v)
	if !ok {
		return ""
	}
	switch style {
	case "long":
		return t.Format("January 2, 2006")
	case "short":
		return t.Format("02 Jan 2006")
	}
	return t.Format("Jan 2, 2006")
}

// timeOf returns the clock value of a Time field as a duration.
func timeOf(v any) (time.Duration, bool) {
	switch x := v.(type) {
	case compat.Time:
		return time.Duration(x), true
	case time.Duration:
		return x, true
	}
	s := document.ToString(v)
	if s == "" {
		return 0, false
	}
	d, err := compat.ParseTime(s)
	return d, err == nil
}

// formatClock mirrors frappe.utils.format_time with "hh:mm a" (twelve=true) or "HH:mm a".
func formatClock(v any, twelve bool) string {
	d, ok := timeOf(v)
	if !ok {
		return ""
	}
	t := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(d)
	if twelve {
		return t.Format("03:04 PM")
	}
	return t.Format("15:04 PM")
}

// formatTimezone ports utils.format_timezone: "Asia/Kolkata" -> "Asia/Kolkata (GMT+5:30)".
func formatTimezone(tz string, at any) string {
	if tz == "" {
		return ""
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || !strings.Contains(tz, "/") && tz != "UTC" {
		return tz
	}
	moment := time.Now().In(loc)
	if t, ok := toTime(at); ok {
		moment = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
	}
	_, off := moment.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	mins := off / 60
	return fmt.Sprintf("%s (GMT%s%d:%02d)", tz, sign, mins/60, mins%60)
}

func siteURL(p *platform.Platform, path string) string {
	host := p.Cfg.SiteName
	if host == "" {
		return path
	}
	if strings.HasPrefix(host, "http") {
		return strings.TrimRight(host, "/") + path
	}
	return "https://" + host + path
}

// outgoingMailConfigured mirrors the Email Account / mail_login check of send_confirmation_email.
func outgoingMailConfigured(ctx context.Context, p *platform.Platform) bool {
	if os.Getenv("LMS_SMTP_HOST") != "" {
		return true
	}
	if _, err := p.Store.Meta("Email Account"); err != nil {
		return false
	}
	n, _ := p.Store.Count(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Email Account",
		Filters: store.Eq(map[string]any{"default_outgoing": 1, "enable_outgoing": 1})})
	return n > 0
}

// sendNotificationForPublishedBatch ports lms_batch.send_notification_for_published_batch.
func sendNotificationForPublishedBatch(ctx context.Context, p *platform.Platform, batch document.Doc) error {
	mode := document.ToString(common.Setting(ctx, p, "send_notification_for_published_batches"))
	if mode == "" || !batch.Bool("published") {
		return nil
	}
	sent, _ := p.Store.Value(ctx, p.Model.DB(ctx), "LMS Batch", batch.Name(), "notification_sent")
	if compat.Truthy(sent) {
		return nil
	}
	var err error
	if mode == "Email" {
		err = sendPublishedBatchEmail(ctx, p, batch)
	} else {
		err = sendPublishedBatchSystemNotification(ctx, p, batch)
	}
	if err != nil {
		return err
	}
	return p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Batch", batch.Name(), document.Doc{"notification_sent": 1})
}

func enabledUsers(ctx context.Context, p *platform.Platform) []string {
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: []string{"name"},
		Filters: store.Eq(map[string]any{"enabled": 1})})
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Name())
	}
	return out
}

func sendPublishedBatchEmail(ctx context.Context, p *platform.Platform, batch document.Doc) error {
	q := p.Model.DB(ctx)
	brandName, _ := p.Store.SingleValue(ctx, q, "Website Settings", "app_name")
	brandLogo, _ := p.Store.SingleValue(ctx, q, "Website Settings", "banner_image")
	instructors := getInstructors(ctx, p, "LMS Batch", batch.Name())
	var to []string
	var instr []map[string]any
	for _, in := range instructors {
		to = append(to, in.Name())
		initial := ""
		if r, _ := utf8.DecodeRuneInString(in.Str("full_name")); r != utf8.RuneError {
			initial = strings.ToUpper(string(r))
		}
		instr = append(instr, map[string]any{"full_name": in.Str("full_name"), "user_image": in.Str("user_image"), "initial": initial})
	}
	html, err := render("published_batch_notification", pongo2.Context{
		"brand_logo": document.ToString(brandLogo), "brand_name": document.ToString(brandName),
		"title": batch.Str("title"), "short_introduction": batch.Str("description"),
		"start_date_short": formatDate(batch["start_date"], "short"), "end_date": dateStr(batch["end_date"]),
		"end_date_short": formatDate(batch["end_date"], "short"),
		"start_time_24h": formatClock(batch["start_time"], false),
		"timezone":       formatTimezone(batch.Str("timezone"), batch["start_date"]),
		"instructors":    instr,
		"batch_url":      siteURL(p, common.LMSRoute(p, "batches/"+batch.Name())),
	})
	if err != nil {
		return err
	}
	// frappe.sendmail(recipients=instructors, bcc=students): one message per
	// recipient keeps student addresses private.
	recipients := append(append([]string{}, to...), enabledUsers(ctx, p)...)
	subject := fmt.Sprintf("A new course has been published on %s", document.ToString(brandName))
	seen := map[string]bool{}
	for _, r := range recipients {
		if seen[r] || r == "Guest" || r == "Administrator" {
			continue
		}
		seen[r] = true
		if err := p.Mail.Send(ctx, platform.Mail{To: []string{r}, Subject: subject, HTML: html}); err != nil {
			return err
		}
	}
	return nil
}

func sendPublishedBatchSystemNotification(ctx context.Context, p *platform.Platform, batch document.Doc) error {
	instructors := getInstructors(ctx, p, "LMS Batch", batch.Name())
	from, fromName := "", ""
	if len(instructors) > 0 {
		from, fromName = instructors[0].Name(), instructors[0].Str("full_name")
	}
	return notify.NotifyAll(ctx, p, enabledUsers(ctx, p), notify.Notification{
		FromUser:     from,
		Subject:      fmt.Sprintf("%s has published a new batch %s", bold(fromName), bold(batch.Str("title"))),
		EmailContent: fmt.Sprintf("A new batch '%s' has been published that might interest you. Check it out!", batch.Str("title")),
		DocumentType: "LMS Batch",
		DocumentName: batch.Name(),
		Link:         common.LMSRoute(p, "batches/"+batch.Name()),
	})
}

// getInstructors ports utils.get_instructors.
func getInstructors(ctx context.Context, p *platform.Platform, doctype, name string) []document.Doc {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT u.name, u.username, u.full_name, u.user_image, u.first_name, u.bio
		FROM course_instructor ci JOIN "user" u ON u.name = ci.instructor
		WHERE ci.parent = $1 AND ci.parenttype = $2 ORDER BY ci.idx`, name, doctype)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []document.Doc{}
	for rows.Next() {
		var n string
		var un, fn, img, first, bio *string
		if rows.Scan(&n, &un, &fn, &img, &first, &bio) != nil {
			continue
		}
		out = append(out, document.Doc{"name": n, "username": nz(un), "full_name": nz(fn), "user_image": nz(img), "first_name": nz(first), "bio": nz(bio)})
	}
	return out
}

func nz(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// sendBatchStartReminder ports lms_batch.send_batch_start_reminder (daily).
func sendBatchStartReminder(ctx context.Context, p *platform.Platform) error {
	q := p.Model.DB(ctx)
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	batches, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Batch",
		Fields:  []string{"name", "title", "start_date", "start_time", "medium", "show_live_class", "evaluation", "evaluation_end_date"},
		Filters: store.Eq(map[string]any{"start_date": tomorrow, "published": 1})})
	if err != nil {
		return err
	}
	for _, b := range batches {
		students, err := batchStudents(ctx, p, b.Name())
		if err != nil {
			return err
		}
		for _, s := range students {
			if err := sendBatchStartMail(ctx, p, b, s); err != nil {
				return err
			}
		}
	}
	return nil
}

func batchStudents(ctx context.Context, p *platform.Platform, batch string) ([]document.Doc, error) {
	return p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Batch Enrollment",
		Fields: []string{"member", "member_name"}, Filters: store.Eq(map[string]any{"batch": batch})})
}

func sendBatchStartMail(ctx context.Context, p *platform.Platform, b, student document.Doc) error {
	subject := fmt.Sprintf("You're enrolled in %s – start whenever you're ready", b.Str("title"))
	tpl := "batch_start_reminder_recorded"
	if b.Bool("show_live_class") {
		subject = fmt.Sprintf("Your batch %s is starting tomorrow", b.Str("title"))
		tpl = "batch_start_reminder"
	}
	html, err := render(tpl, pongo2.Context{
		"student_name": student.Str("member_name"), "title": b.Str("title"),
		"start_date_long": formatDate(b["start_date"], "long"), "start_time_12h": formatClock(b["start_time"], true),
		"medium": b.Str("medium"), "evaluation": b.Bool("evaluation"),
		"evaluation_end_date": dateStr(b["evaluation_end_date"]), "evaluation_end_date_long": formatDate(b["evaluation_end_date"], "long"),
		"batch_route": common.LMSRoute(p, "batches/"+b.Name()),
	})
	if err != nil {
		return err
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{student.Str("member")}, Subject: subject, HTML: html})
}

// sendLiveClassReminder ports lms_live_class.send_live_class_reminder (daily).
func sendLiveClassReminder(ctx context.Context, p *platform.Platform) error {
	classes, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Live Class",
		Fields:  []string{"name", "batch_name", "title", "date", "time"},
		Filters: store.Eq(map[string]any{"date": time.Now().Format("2006-01-02")})})
	if err != nil {
		return err
	}
	for _, lc := range classes {
		students, err := batchStudents(ctx, p, lc.Str("batch_name"))
		if err != nil {
			return err
		}
		for _, s := range students {
			html, err := render("live_class_reminder", pongo2.Context{
				"student_name": s.Str("member_name"), "title": lc.Str("title"),
				"date_long": formatDate(lc["date"], "long"), "time_12h": formatClock(lc["time"], true),
				"batch_route": common.LMSRoute(p, "batches/"+lc.Str("batch_name")),
			})
			if err != nil {
				return err
			}
			if err := p.Mail.Send(ctx, platform.Mail{To: []string{s.Str("member")},
				Subject: fmt.Sprintf("Your class on %s is today", lc.Str("title")), HTML: html}); err != nil {
				return err
			}
		}
	}
	return nil
}
