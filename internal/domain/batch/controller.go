package batch

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

var slugNotAllowed = regexp.MustCompile(`[^a-z0-9]+`)

// generateSlug ports utils.generate_slug / slugify: "title", then "title-2", "title-3"...
func generateSlug(ctx context.Context, q store.DB, doctype, title string) (string, error) {
	slug := strings.Trim(slugNotAllowed.ReplaceAllString(strings.ToLower(title), "-"), "-")
	table := store.QI(schema.TableName(doctype))
	taken := func(n string) bool {
		var ok bool
		_ = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE name = $1)", n).Scan(&ok)
		return ok
	}
	if !taken(slug) {
		return slug, nil
	}
	for i := 2; ; i++ {
		if c := fmt.Sprintf("%s-%d", slug, i); !taken(c) {
			return c, nil
		}
	}
}

// registerBatch ports the LMS Batch controller (lms_batch.py).
func registerBatch(p *platform.Platform) {
	p.Hooks.On("LMS Batch", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if hc.Doc.Name() == "" && hc.Doc.Str("title") != "" {
			n, err := generateSlug(hc.Ctx, hc.Tx, "LMS Batch", hc.Doc.Str("title"))
			if err != nil {
				return err
			}
			hc.Doc["name"] = n
		}
		return nil
	})
	p.Hooks.On("LMS Batch", hooks.Validate, func(hc *hooks.Ctx) error { return validateBatch(p, hc) })
	p.Hooks.On("LMS Batch", hooks.AfterCommit, func(hc *hooks.Ctx) error {
		if hc.Doc.Bool("published") && (hc.Old == nil || !hc.Old.Bool("published")) {
			doc := hc.Doc
			p.Jobs.Enqueue("send_notification_for_published_batch", func(ctx context.Context) error {
				return sendNotificationForPublishedBatch(ctx, p, doc)
			})
		}
		return nil
	})
}

func validateBatch(p *platform.Platform, hc *hooks.Ctx) error {
	d := hc.Doc
	for _, f := range []string{"title", "start_date", "end_date", "start_time", "end_time", "timezone", "description", "batch_details"} {
		if err := mandatory(p, d, f); err != nil {
			return err
		}
	}
	checks := []func(*platform.Platform, *hooks.Ctx) error{
		validateSeatsLeft, validateBatchEndDate, validateBatchTime, validateDuplicateCourses,
		validatePaidBatch, validateDuplicateAssessments, validateTimetable, validateEvaluationEndDate,
		validateConferencingProvider,
	}
	for _, c := range checks {
		if err := c(p, hc); err != nil {
			return err
		}
	}
	return nil
}

// mandatory emulates Frappe's _validate_mandatory for reqd fields.
func mandatory(p *platform.Platform, d document.Doc, field string) error {
	dt, err := p.Store.Meta("LMS Batch")
	if err != nil {
		return err
	}
	f, ok := dt.Field(field)
	if !ok || !bool(f.Reqd) {
		return nil
	}
	if strings.TrimSpace(d.Str(field)) == "" {
		return compat.Mandatory("Error: Value missing for LMS Batch: %s", f.Label)
	}
	return nil
}

func validateSeatsLeft(p *platform.Platform, hc *hooks.Ctx) error {
	seats := hc.Doc.Int("seat_count")
	if seats < 0 {
		return compat.Validation("Seat count cannot be negative.")
	}
	if seats == 0 || hc.Doc.Name() == "" {
		return nil
	}
	var students int64
	_ = hc.Tx.QueryRow(hc.Ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1`, hc.Doc.Name()).Scan(&students)
	if seats < students {
		return compat.Validation("There are no seats available in this batch.")
	}
	return nil
}

func validateBatchEndDate(_ *platform.Platform, hc *hooks.Ctx) error {
	if dateStr(hc.Doc["end_date"]) < dateStr(hc.Doc["start_date"]) {
		return compat.Validation("Batch end date cannot be before the batch start date")
	}
	return nil
}

func validateBatchTime(_ *platform.Platform, hc *hooks.Ctx) error {
	s, e := hc.Doc.Str("start_time"), hc.Doc.Str("end_time")
	if s != "" && e != "" && parseClock(s) >= parseClock(e) {
		return compat.Validation("Batch start time cannot be greater than or equal to end time.")
	}
	return nil
}

func validateDuplicateCourses(p *platform.Platform, hc *hooks.Ctx) error {
	if d := firstDuplicate(document.ToDocs(hc.Doc["courses"]), "course"); d != "" {
		title, _ := p.Store.Value(hc.Ctx, hc.Tx, "LMS Course", d, "title")
		return compat.Validation("Course %s has already been added to this batch.", bold(document.ToString(title)))
	}
	return nil
}

func validatePaidBatch(_ *platform.Platform, hc *hooks.Ctx) error {
	if hc.Doc.Bool("paid_batch") && (hc.Doc.Float("amount") == 0 || hc.Doc.Str("currency") == "") {
		return compat.Validation("Amount and currency are required for paid batches.")
	}
	return nil
}

func validateDuplicateAssessments(p *platform.Platform, hc *hooks.Ctx) error {
	rows := document.ToDocs(hc.Doc["assessment"])
	if d := firstDuplicate(rows, "assessment_name"); d != "" {
		var dt string
		for _, r := range rows {
			if r.Str("assessment_name") == d {
				dt = r.Str("assessment_type")
			}
		}
		var title any
		if _, err := p.Store.Meta(dt); err == nil {
			title, _ = p.Store.Value(hc.Ctx, hc.Tx, dt, d, "title")
		}
		return compat.Validation("Assessment %s has already been added to this batch.", bold(document.ToString(title)))
	}
	return nil
}

func validateTimetable(_ *platform.Platform, hc *hooks.Ctx) error {
	bs, be := parseClock(hc.Doc.Str("start_time")), parseClock(hc.Doc.Str("end_time"))
	sd, ed := dateStr(hc.Doc["start_date"]), dateStr(hc.Doc["end_date"])
	for i, row := range document.ToDocs(hc.Doc["timetable"]) {
		idx := row.Int("idx")
		if idx == 0 {
			idx = int64(i + 1)
		}
		if row.Str("start_time") != "" && row.Str("end_time") != "" {
			s, e := parseClock(row.Str("start_time")), parseClock(row.Str("end_time"))
			if s >= e {
				return compat.Validation("Row #%d Start time cannot be greater than or equal to end time.", idx)
			}
			if s < bs || s > be {
				return compat.Validation("Row #%d Start time cannot be outside the batch duration.", idx)
			}
			if e < bs || e > be {
				return compat.Validation("Row #%d End time cannot be outside the batch duration.", idx)
			}
		}
		if d := dateStr(row["date"]); d < sd || d > ed {
			return compat.Validation("Row #%d Date cannot be outside the batch duration.", idx)
		}
	}
	return nil
}

func validateEvaluationEndDate(_ *platform.Platform, hc *hooks.Ctx) error {
	ev := dateStr(hc.Doc["evaluation_end_date"])
	if ev != "" && ev < dateStr(hc.Doc["end_date"]) {
		return compat.Validation("Evaluation end date cannot be less than the batch end date.")
	}
	return nil
}

func validateConferencingProvider(p *platform.Platform, hc *hooks.Ctx) error {
	if hc.IsNew {
		return nil
	}
	switch hc.Doc.Str("conferencing_provider") {
	case "Google Meet":
		acc := hc.Doc.Str("google_meet_account")
		if acc == "" {
			return compat.Validation("Please select a Google Meet account for this batch.")
		}
		gm, err := p.Store.Get(hc.Ctx, hc.Tx, "LMS Google Meet Settings", acc)
		if err != nil {
			return err
		}
		if !gm.Bool("enabled") {
			return compat.Validation("The selected Google Meet account is disabled. Please enable it or select another account.")
		}
		if gm.Str("google_calendar") == "" {
			return compat.Validation("The selected Google Meet account does not have a Google Calendar configured.")
		}
	case "Zoom":
		if hc.Doc.Str("zoom_account") == "" {
			return compat.Validation("Please select a Zoom account for this batch.")
		}
	}
	return nil
}

// dateStr normalises a Date value (compat.Date, time.Time or string) to YYYY-MM-DD.
func dateStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case compat.Date:
		return compat.FormatDate(time.Time(x))
	case compat.Datetime:
		return compat.FormatDate(time.Time(x))
	case time.Time:
		return compat.FormatDate(x)
	}
	s := document.ToString(v)
	if len(s) > 10 {
		s = s[:10]
	}
	return s
}

// parseClock parses "HH:MM[:SS[.ffffff]]" (or a compat.Time) into a duration.
func parseClock(s string) time.Duration {
	var h, m int
	var sec float64
	_, _ = fmt.Sscanf(s, "%d:%d:%f", &h, &m, &sec)
	if !strings.Contains(s, ":") {
		return 0
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec*float64(time.Second))
}
