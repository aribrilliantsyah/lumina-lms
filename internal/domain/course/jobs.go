package course

import (
	"context"
	"embed"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"

	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/domain/notify"
	"lms/internal/platform"
)

//go:embed templates/*.html
var templateFS embed.FS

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

func siteURL(p *platform.Platform) string {
	host := p.Cfg.SiteName
	if host == "" || strings.HasPrefix(host, "http") {
		return strings.TrimRight(host, "/")
	}
	return "https://" + host
}

func registerJobs(p *platform.Platform) {
	if p.Periodic == nil {
		return
	}
	p.Periodic("lms_course.update_course_statistics", "@hourly", func(ctx context.Context) error {
		return updateCourseStatistics(ctx, p)
	})
	p.Periodic("lms_course.send_notification_for_published_courses", "@daily", func(ctx context.Context) error {
		return sendNotificationForPublishedCourses(ctx, p)
	})
}

// sendEmailToInterestedUsers ports LMSCourse.send_email_to_interested_users.
func sendEmailToInterestedUsers(ctx context.Context, p *platform.Platform, course document.Doc) error {
	q := db(ctx, p)
	interested, err := queryMaps(ctx, q, `SELECT name, "user" FROM lms_course_interest WHERE course = $1`, course.Name())
	if err != nil {
		return err
	}
	subject := course.Str("title") + " is available!"
	args := pongo2.Context{
		"title":       course.Str("title"),
		"course_link": common.LMSRoute(p, "courses/"+course.Name()),
		"app_name":    singleStr(ctx, p, "System Settings", "app_name"),
		"site_url":    siteURL(p),
	}
	for _, row := range interested {
		user := row.Str("user")
		args["first_name"] = scalar(ctx, q, `SELECT first_name FROM "user" WHERE name = $1`, user)
		html, err := render("lms_course_interest", args)
		if err != nil {
			return err
		}
		p.Jobs.Enqueue("course_interest_mail", func(jctx context.Context) error {
			return p.Mail.Send(jctx, platform.Mail{To: []string{user}, Subject: subject, HTML: html})
		})
		if _, err := q.Exec(ctx, `UPDATE lms_course_interest SET email_sent = 1 WHERE name = $1`, row.Str("name")); err != nil {
			return err
		}
	}
	return nil
}

// sendNotificationForPublishedCourses ports lms_course.send_notification_for_published_courses.
func sendNotificationForPublishedCourses(ctx context.Context, p *platform.Platform) error {
	mode := document.ToString(common.Setting(ctx, p, "send_notification_for_published_courses"))
	if mode == "" {
		return nil
	}
	q := db(ctx, p)
	courses, err := queryMaps(ctx, q, `SELECT name, title, coalesce(short_introduction, '') AS short_introduction FROM lms_course
		WHERE published_on = $1 AND coalesce(notification_sent, 0) = 0`, time.Now().Format("2006-01-02"))
	if err != nil || len(courses) == 0 {
		return err
	}
	students, err := pluck(ctx, q, `SELECT name FROM "user" WHERE enabled = 1`)
	if err != nil {
		return err
	}
	for _, c := range courses {
		var err error
		if mode == "Email" {
			err = emailPublishedCourse(ctx, p, c, students)
		} else {
			err = notifyPublishedCourse(ctx, p, c, students)
		}
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `UPDATE lms_course SET notification_sent = 1 WHERE name = $1`, c.Name()); err != nil {
			return err
		}
	}
	return nil
}

func emailPublishedCourse(ctx context.Context, p *platform.Platform, c document.Doc, students []string) error {
	brand := singleStr(ctx, p, "Website Settings", "app_name")
	logo := singleStr(ctx, p, "Website Settings", "banner_image")
	instructors := getInstructors(ctx, p, "LMS Course", c.Name())
	var to []string
	var inst []map[string]any
	for _, i := range instructors {
		to = append(to, i.Name())
		inst = append(inst, i.AsMap())
	}
	html, err := render("published_course_notification", pongo2.Context{
		"brand_logo": logo, "brand_name": brand, "title": c.Str("title"),
		"short_introduction": c.Str("short_introduction"), "instructors": inst,
		"course_url": siteURL(p) + common.LMSRoute(p, "courses/"+c.Name()),
	})
	if err != nil {
		return err
	}
	subject := "A new course has been published on " + brand
	// bcc: every student receives their own copy.
	for _, r := range append(to, students...) {
		if err := p.Mail.Send(ctx, platform.Mail{To: []string{r}, Subject: subject, HTML: html}); err != nil {
			slog.Warn("published course mail failed", "to", r, "err", err)
		}
	}
	return nil
}

func notifyPublishedCourse(ctx context.Context, p *platform.Platform, c document.Doc, students []string) error {
	q := db(ctx, p)
	instructors, err := pluck(ctx, q, `SELECT instructor FROM course_instructor WHERE parent = $1 ORDER BY idx`, c.Name())
	if err != nil {
		return err
	}
	from, name := "", ""
	if len(instructors) > 0 {
		from = instructors[0]
		name = scalar(ctx, q, `SELECT full_name FROM "user" WHERE name = $1`, from)
	}
	return notify.NotifyAll(ctx, p, students, notify.Notification{
		Subject:      "<b>" + pyStr(name) + "</b> has published a new course <b>" + c.Str("title") + "</b>",
		EmailContent: "A new course '" + c.Str("title") + "' has been published that might interest you. Check it out!",
		DocumentType: "LMS Course",
		DocumentName: c.Name(),
		FromUser:     from,
		Type:         "Alert",
		Link:         common.LMSRoute(p, "courses/"+c.Name()),
	})
}

// updateCourseStatistics ports lms_course.update_course_statistics.
func updateCourseStatistics(ctx context.Context, p *platform.Platform) error {
	q := db(ctx, p)
	courses, err := pluck(ctx, q, `SELECT name FROM lms_course`)
	if err != nil {
		return err
	}
	for _, c := range courses {
		lessons := count(ctx, q, `SELECT count(*) FROM lesson_reference WHERE parent IN (SELECT chapter FROM chapter_reference WHERE parent = $1)`, c)
		enrollments := count(ctx, q, `SELECT count(*) FROM lms_enrollment WHERE course = $1 AND member_type = 'Student'`, c)
		rating := 0.0
		if avg, ok := averageRating(ctx, p, c); ok {
			rating = math.Round(avg*1000) / 1000
		}
		if _, err := q.Exec(ctx, `UPDATE lms_course SET lessons = $2, enrollments = $3, rating = $4 WHERE name = $1`,
			c, lessons, enrollments, pyFloat(rating)); err != nil {
			return err
		}
	}
	return nil
}

// singleStr reads one field of a Single doctype ("" when unset or missing).
func singleStr(ctx context.Context, p *platform.Platform, doctype, field string) string {
	v, _ := p.Store.SingleValue(ctx, db(ctx, p), doctype, field)
	return document.ToString(v)
}

// pyFloat formats like Python's str(float): "4.0", "3.667".
func pyFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}
