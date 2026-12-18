package batch

import (
	"context"
	"fmt"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// registerEnrollment ports the LMS Batch Enrollment controller and enroll_in_batch.
func registerEnrollment(p *platform.Platform) {
	p.Hooks.On("LMS Batch Enrollment", hooks.Validate, func(hc *hooks.Ctx) error { return validateBatchEnrollment(p, hc) })
	p.Hooks.On("LMS Batch Enrollment", hooks.AfterInsert, func(hc *hooks.Ctx) error {
		if err := enrollInBatchCourses(hc.Ctx, p, hc.Doc.Str("batch"), hc.Doc.Str("member")); err != nil {
			return err
		}
		if err := sendConfirmationEmail(hc.Ctx, p, hc.Actor, hc.Doc); err != nil {
			return err
		}
		return addMemberToLiveClasses(p, hc)
	})
	p.Methods.Add("lms.lms.doctype.lms_batch_enrollment.lms_batch_enrollment.send_confirmation_email", func(c *echo.Context, a compat.Args) (any, error) {
		var doc document.Doc
		if err := a.JSON("doc", &doc); err != nil || doc == nil {
			return nil, compat.Validation("Invalid doc")
		}
		if doc.Str("doctype") == "" {
			doc["doctype"] = "LMS Batch Enrollment"
		}
		return nil, sendConfirmationEmail(common.Ctx(c), p, common.Actor(c), doc)
	})
	p.Methods.Add("lms.lms.utils.enroll_in_batch", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, enrollInBatch(common.Ctx(c), p, a.String("batch"), a.String("payment_name"))
	})
}

func isEnrollmentAdmin(a actor.Actor) bool {
	return a.HasAnyRole(roleCreator, roleModerator, roleEvaluator)
}

func validateBatchEnrollment(p *platform.Platform, hc *hooks.Ctx) error {
	d, q, ctx := hc.Doc, hc.Tx, hc.Ctx
	if hc.Old != nil {
		for _, f := range []string{"batch", "member"} {
			if d.Str(f) != hc.Old.Str(f) {
				return &compat.Error{ExcType: "CannotChangeConstantError", Status: 417, Messages: []string{
					fmt.Sprintf("%s: %s cannot be changed from %s to %s after enrollment.", d.Name(), label(p, f), hc.Old.Str(f), d.Str(f))}}
			}
		}
	}
	owner := d.Str("owner")
	if owner == "" {
		owner = hc.Actor.User
	}
	if owner != d.Str("member") && !hc.Actor.HasAnyRole(roleModerator, roleEvaluator) {
		return compat.Validation("You must be a Moderator or Batch Evaluator to enroll users in a batch.")
	}
	batch := d.Str("batch")
	var paid, selfEnroll, seats int64
	if err := q.QueryRow(ctx, `SELECT coalesce(paid_batch,0), coalesce(allow_self_enrollment,0), coalesce(seat_count,0)
		FROM lms_batch WHERE name = $1 FOR UPDATE`, batch).Scan(&paid, &selfEnroll, &seats); err != nil {
		return compat.Validation("Could not find LMS Batch %s", batch)
	}
	var dup bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2 AND name <> $3)`,
		batch, d.Str("member"), d.Name()).Scan(&dup)
	if dup {
		return compat.Validation("Member already enrolled in this batch")
	}
	if paid != 0 && !isEnrollmentAdmin(hc.Actor) {
		var payment string
		err := q.QueryRow(ctx, `SELECT name FROM lms_payment WHERE payment_for_document_type = 'LMS Batch'
			AND payment_for_document = $1 AND member = $2 AND payment_received = 1 ORDER BY creation LIMIT 1`, batch, d.Str("member")).Scan(&payment)
		if err != nil {
			return compat.Validation("Payment is required to enroll in this batch.")
		}
		d["payment"] = payment
	}
	if paid == 0 && selfEnroll == 0 && !isEnrollmentAdmin(hc.Actor) {
		return compat.Validation("Enrollment in this batch is restricted. Please contact the Administrator.")
	}
	var enrolled int64
	_ = q.QueryRow(ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1`, batch).Scan(&enrolled)
	if seats != 0 && enrolled >= seats {
		return compat.Validation("There are no seats available in this batch.")
	}
	return nil
}

func label(p *platform.Platform, field string) string {
	if dt, err := p.Store.Meta("LMS Batch Enrollment"); err == nil {
		if f, ok := dt.Field(field); ok && f.Label != "" {
			return f.Label
		}
	}
	return field
}

// enrollInBatchCourses ports validate_course_enrollment: enrol the member in every batch course.
func enrollInBatchCourses(ctx context.Context, p *platform.Platform, batch, member string) error {
	q := p.Model.DB(ctx)
	courses, err := p.Store.Pluck(ctx, q, "Batch Course", "course", store.Eq(map[string]any{"parent": batch}))
	if err != nil {
		return err
	}
	for _, course := range courses {
		_, _ = q.Exec(ctx, `SELECT 1 FROM lms_course WHERE name = $1 FOR UPDATE`, course)
		var ok bool
		_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lms_enrollment WHERE course = $1 AND member = $2)`, course, member).Scan(&ok)
		if ok {
			continue
		}
		if _, err := p.Model.Insert(ctx, document.Doc{"doctype": "LMS Enrollment", "course": course,
			"member": member, "enrollment_from_batch": batch}); err != nil {
			return err
		}
	}
	return nil
}

// addMemberToLiveClasses ports add_member_to_live_class (scoped ignore_permissions).
func addMemberToLiveClasses(p *platform.Platform, hc *hooks.Ctx) error {
	ctx := hc.Ctx
	rows, err := p.Store.List(ctx, hc.Tx, store.ListQuery{Doctype: "LMS Live Class", Fields: []string{"name", "event"},
		Filters: store.Eq(map[string]any{"batch_name": hc.Doc.Str("batch")})})
	if err != nil {
		return err
	}
	member := hc.Doc.Str("member")
	for _, lc := range rows {
		if lc.Str("event") == "" {
			continue
		}
		if _, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "Event Participants",
			"reference_doctype": "User", "reference_docname": member, "email": member,
			"parent": lc.Str("event"), "parenttype": "Event", "parentfield": "event_participants"}); err != nil {
			return err
		}
	}
	return nil
}

// sendConfirmationEmail ports lms_batch_enrollment.send_confirmation_email.
func sendConfirmationEmail(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc) error {
	isAdmin := a.HasAnyRole(roleModerator, roleEvaluator)
	if doc.Str("member") != a.User && !isAdmin {
		return compat.Permission("You do not have permission to send confirmation emails for this enrollment.")
	}
	if doc.Bool("confirmation_email_sent") || !outgoingMailConfigured(ctx, p) {
		return nil
	}
	if err := sendBatchConfirmation(ctx, p, doc); err != nil {
		return err
	}
	if doc.Name() == "" {
		return nil
	}
	// Only the enrollment row carries the flag; a caller-supplied doctype is not trusted.
	return p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Batch Enrollment", doc.Name(), document.Doc{"confirmation_email_sent": 1})
}

func sendBatchConfirmation(ctx context.Context, p *platform.Platform, doc document.Doc) error {
	q := p.Model.DB(ctx)
	b, err := p.Store.Get(ctx, q, "LMS Batch", doc.Str("batch"))
	if err != nil {
		return err
	}
	memberName := doc.Str("member_name")
	if memberName == "" {
		v, _ := p.Store.Value(ctx, q, "User", doc.Str("member"), "full_name")
		memberName = document.ToString(v)
	}
	args := pongo2.Context{"title": b.Str("title"), "student_name": memberName, "start_time": b.Str("start_time"),
		"start_date": dateStr(b["start_date"]), "medium": b.Str("medium"), "name": b.Name()}
	subject := fmt.Sprintf("Enrollment Confirmation for %s", b.Str("title"))
	custom := b.Str("confirmation_email_template")
	if custom == "" {
		custom = document.ToString(common.Setting(ctx, p, "batch_confirmation_template"))
	}
	var html string
	if custom != "" {
		html, subject, err = renderEmailTemplate(ctx, p, custom, args)
		if err != nil {
			return err
		}
	}
	if html == "" {
		args["start_date_medium"] = formatDate(b["start_date"], "medium")
		args["start_time_12h"] = formatClock(b["start_time"], true)
		args["batch_route"] = common.LMSRoute(p, "batches/"+b.Name())
		if html, err = render("batch_confirmation", args); err != nil {
			return err
		}
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{doc.Str("member")}, Subject: subject, HTML: html})
}

// renderEmailTemplate ports frappe get_email_template (Jinja subject + response).
// It returns an empty body when the Email Template doctype is not installed.
func renderEmailTemplate(ctx context.Context, p *platform.Platform, name string, args pongo2.Context) (string, string, error) {
	if _, err := p.Store.Meta("Email Template"); err != nil {
		return "", "", nil
	}
	t, err := p.Store.Get(ctx, p.Model.DB(ctx), "Email Template", name)
	if err != nil {
		return "", "", err
	}
	body := t.Str("response")
	if t.Bool("use_html") {
		body = t.Str("response_html")
	}
	renderStr := func(s string) (string, error) {
		tpl, err := pongo2.FromString(s)
		if err != nil {
			return "", err
		}
		return tpl.Execute(args)
	}
	subject, err := renderStr(t.Str("subject"))
	if err != nil {
		return "", "", err
	}
	html, err := renderStr(body)
	return html, subject, err
}

// enrollInBatch ports utils.enroll_in_batch / create_enrollment.
func enrollInBatch(ctx context.Context, p *platform.Platform, batch, paymentName string) error {
	q := p.Model.DB(ctx)
	if ok, _ := p.Store.Exists(ctx, q, "LMS Batch", batch); !ok {
		return compat.Validation("The specified batch does not exist.")
	}
	doc := document.Doc{"doctype": "LMS Batch Enrollment", "member": actor.From(ctx).User, "batch": batch}
	if paymentName != "" {
		if pay, err := p.Store.Get(ctx, q, "LMS Payment", paymentName); err == nil {
			doc["payment"] = pay.Name()
			doc["source"] = pay["source"]
		}
	}
	_, err := p.Model.Insert(ctx, doc)
	return err
}
