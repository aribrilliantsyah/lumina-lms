package evaluation

import (
	"context"
	"embed"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

//go:embed templates/*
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

func registerCertificates(p *platform.Platform) {
	p.Methods.Add("lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", func(c *echo.Context, a compat.Args) (any, error) {
		return createCertificate(common.Ctx(c), p, a.String("course"))
	})
	p.Methods.Add("lms.lms.api.get_certification_details", func(c *echo.Context, a compat.Args) (any, error) {
		course, ok := a["course"].(string)
		if !ok {
			return nil, compat.Validation("course must be a string")
		}
		return certificationDetails(common.Ctx(c), p, course)
	})
	p.Methods.Add("lms.lms.api.get_certification_categories", func(c *echo.Context, a compat.Args) (any, error) {
		return certificationCategories(common.Ctx(c), p)
	})
	p.Methods.Register(compat.Method{Name: "lms.lms.api.save_evaluation_details", Methods: []string{"POST"},
		Handler: func(c *echo.Context, a compat.Args) (any, error) { return saveEvaluationDetails(common.Ctx(c), p, a) }})
	p.Methods.Register(compat.Method{Name: "lms.lms.api.save_certificate_details", Methods: []string{"POST"},
		Handler: func(c *echo.Context, a compat.Args) (any, error) { return saveCertificateDetails(common.Ctx(c), p, a) }})
	p.Methods.Add("lms.lms.doctype.lms_certificate_evaluation.lms_certificate_evaluation.create_lms_certificate", func(c *echo.Context, a compat.Args) (any, error) {
		return createLMSCertificate(common.Ctx(c), p, a)
	})
	registerCertificateHooks(p)
}

// registerCertificateHooks ports LMSCertificate / LMSCertificateEvaluation controllers.
func registerCertificateHooks(p *platform.Platform) {
	for _, dt := range []string{"LMS Certificate", "LMS Certificate Evaluation", requestDT} {
		p.Hooks.On(dt, hooks.BeforeInsert, func(hc *hooks.Ctx) error {
			selectDefaults(p, hc.Doc)
			return nil
		})
	}
	p.Hooks.On("LMS Certificate", hooks.Validate, func(hc *hooks.Ctx) error {
		if err := validateCertificateCriteria(hc.Ctx, p, hc.Actor, hc.Doc); err != nil {
			return err
		}
		return validateDuplicateCertificate(hc.Ctx, p, hc.Doc)
	})
	p.Hooks.On("LMS Certificate", hooks.AfterInsert, func(hc *hooks.Ctx) error {
		if !outgoingMailConfigured(hc.Ctx, p) {
			return nil
		}
		return sendCertificationMail(hc.Ctx, p, hc.Doc)
	})
	p.Hooks.On("LMS Certificate Evaluation", hooks.Validate, func(hc *hooks.Ctx) error {
		st := hc.Doc.Str("status")
		if st != "Pending" && st != "In Progress" && hc.Doc.Float("rating") == 0 {
			return compat.Validation("Rating cannot be 0")
		}
		return nil
	})
}

func validateCertificateCriteria(ctx context.Context, p *platform.Platform, a actor.Actor, d document.Doc) error {
	course, batch, member := d.Str("course"), d.Str("batch_name"), d.Str("member")
	// An uploaded certificate is its own evidence (offline or earlier training),
	// so staff may record it without the enrollment/completion checks.
	if d.Str("source") == sourceUploaded && a.HasAnyRole(common.RoleModerator, common.RoleInstructor, common.RoleEvaluator, "System Manager") {
		return nil
	}
	if course == "" && batch == "" && !a.HasAnyRole(common.RoleModerator, common.RoleInstructor, common.RoleEvaluator) {
		return compat.Validation("Course or Batch is required to issue a certificate.")
	}
	if batch != "" {
		if !exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, member) {
			return compat.Validation("Certification cannot be issued as the member is not enrolled in this batch.")
		}
		return nil
	}
	if course == "" {
		return nil
	}
	m := access.GetMembership(ctx, p.Model.DB(ctx), course, member)
	if m == nil {
		return compat.Validation("Certification cannot be issued as the member is not enrolled in this course.")
	}
	enabled, _ := p.Store.Value(ctx, p.Model.DB(ctx), "LMS Course", course, "enable_certification")
	if compat.Truthy(enabled) && m.Progress < 100 {
		return compat.Validation("Certification cannot be issued as the member has not completed the course.")
	}
	return nil
}

func validateDuplicateCertificate(ctx context.Context, p *platform.Platform, d document.Doc) error {
	q := p.Model.DB(ctx)
	course, batch, member := d.Str("course"), d.Str("batch_name"), d.Str("member")
	fullName := func() string {
		v, _ := p.Store.Value(ctx, q, "User", member, "full_name")
		return document.ToString(v)
	}
	if course != "" {
		filters := []store.Filter{{Field: "member", Op: "=", Value: member}, {Field: "name", Op: "!=", Value: d.Name()},
			{Field: "course", Op: "=", Value: course}}
		if batch != "" {
			filters = append(filters, store.Filter{Field: "batch_name", Op: "=", Value: batch})
		} else {
			filters = append(filters, store.Filter{Field: "batch_name", Op: "is", Value: "not set"})
		}
		dups, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Certificate", Fields: []string{"name", "course_title"}, Filters: filters})
		if err != nil {
			return err
		}
		if len(dups) > 0 {
			return compat.Validation("%s is already certified for the course %s", fullName(), dups[0].Str("course_title"))
		}
	}
	if batch != "" {
		dups, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Certificate", Fields: []string{"name", "batch_title"},
			Filters: []store.Filter{{Field: "member", Op: "=", Value: member}, {Field: "name", Op: "!=", Value: d.Name()},
				{Field: "batch_name", Op: "=", Value: batch}}})
		if err != nil {
			return err
		}
		if len(dups) > 0 {
			return compat.Validation("%s is already certified for the batch %s", fullName(), dups[0].Str("batch_title"))
		}
	}
	return nil
}

func outgoingMailConfigured(ctx context.Context, p *platform.Platform) bool {
	return common.OutgoingMailConfigured(ctx, p, nil)
}

func sendCertificationMail(ctx context.Context, p *platform.Platform, d document.Doc) error {
	title, _ := p.Store.Value(ctx, p.Model.DB(ctx), "LMS Course", d.Str("course"), "title")
	subject := "Congratulations on getting certified!"
	html, err := render("certification", pongo2.Context{"member_name": d.Str("member_name"), "course_name": d.Str("course"),
		"course_title": document.ToString(title), "name": d.Name(), "template": d.Str("template")})
	if err != nil {
		return err
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{d.Str("member")}, Subject: subject, HTML: html})
}

// latestCertificate ports get_latest_certificate: course-level first, then most recent.
func latestCertificate(ctx context.Context, p *platform.Platform, member, course string) (document.Doc, error) {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT name, template, issue_date FROM lms_certificate
		WHERE member = $1 AND course = $2
		ORDER BY CASE WHEN batch_name IS NULL OR batch_name = '' THEN 0 ELSE 1 END, issue_date DESC NULLS LAST, creation DESC LIMIT 1`, member, course)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var name string
	var tpl *string
	var issue *time.Time
	if err := rows.Scan(&name, &tpl, &issue); err != nil {
		return nil, err
	}
	out := document.Doc{"name": name, "template": nil, "issue_date": nil}
	if tpl != nil {
		out["template"] = *tpl
	}
	if issue != nil {
		out["issue_date"] = compat.Date(*issue)
	}
	return out, nil
}

func createCertificate(ctx context.Context, p *platform.Platform, course string) (any, error) {
	user := actor.From(ctx).User
	q := p.Model.DB(ctx)
	cert, err := latestCertificate(ctx, p, user, course)
	if err != nil {
		return nil, err
	}
	if cert != nil {
		rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Certificate", Fields: []string{"name", "course", "template"},
			Filters: store.Eq(map[string]any{"name": cert.Name()})})
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		return rows[0], nil
	}
	m := access.GetMembership(ctx, q, course, user)
	if m == nil {
		return nil, compat.Validation("You are not enrolled in this course.")
	}
	enabled, _ := p.Store.Value(ctx, q, "LMS Course", course, "enable_certification")
	if !compat.Truthy(enabled) {
		return nil, compat.Validation("Certification is not enabled for this course.")
	}
	if m.Progress < 100 {
		return nil, compat.Validation("You have not completed the course yet.")
	}
	certTpl, _ := p.Store.Value(ctx, q, "LMS Course", course, "certificate_template")
	return p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "LMS Certificate", "member": user, "course": course,
		"issue_date": compat.FormatDate(today(ctx, p)), "template": defaultCertificateTemplate(),
		"certificate_template": nilIfEmpty(document.ToString(certTpl)), "published": 1, ignorePerms: 1})
}

// defaultCertificateTemplate: the install sets the LMS Certificate default print format to "Certificate".
func defaultCertificateTemplate() string { return defaultPrintFormat }

func certificationDetails(ctx context.Context, p *platform.Platform, course string) (any, error) {
	a := actor.From(ctx)
	q := p.Model.DB(ctx)
	var membership any
	m := access.GetMembership(ctx, q, course, a.User)
	if m != nil {
		membership = map[string]any{"name": m.Name, "purchased_certificate": boolInt(m.PurchasedCertificate)}
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course", Fields: []string{"title", "paid_certificate", "evaluator", "published"},
		Filters: store.Eq(map[string]any{"name": course})})
	if err != nil {
		return nil, err
	}
	details := document.Doc{}
	if len(rows) > 0 {
		details = rows[0]
		if !details.Bool("published") && !access.CanModifyCourse(ctx, q, course, a.User) && m == nil {
			return nil, compat.Permission("You do not have permission to view this course.")
		}
	}
	cert, err := latestCertificate(ctx, p, a.User, course)
	if err != nil {
		return nil, err
	}
	var evaluator any
	if m != nil && m.PurchasedCertificate {
		evaluator = details["evaluator"]
	}
	var certOut any
	if cert != nil {
		certOut = cert
	}
	return map[string]any{"title": details["title"], "membership": membership, "paid_certificate": details["paid_certificate"],
		"evaluator": evaluator, "certificate": certOut}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func certificationCategories(ctx context.Context, p *platform.Platform) (any, error) {
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Certificate", Fields: []string{"course_title", "batch_title"},
		Filters: store.Eq(map[string]any{"published": 1})})
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, r := range rows {
		cat := r.Str("course_title")
		if cat == "" {
			cat = r.Str("batch_title")
		}
		if cat == "" || seen[cat] {
			continue
		}
		seen[cat] = true
		out = append(out, map[string]any{"label": cat, "value": cat})
	}
	return out, nil
}

// lockMember serialises saves per member (frappe.db.get_value(..., for_update=True)).
func lockMember(ctx context.Context, p *platform.Platform, member string) {
	_, _ = p.Model.DB(ctx).Exec(ctx, `SELECT name FROM "user" WHERE name = $1 FOR UPDATE`, member)
}

func findForMember(ctx context.Context, p *platform.Platform, doctype, member, course, batch string) (string, error) {
	filters := []store.Filter{{Field: "member", Op: "=", Value: member}, {Field: "course", Op: "=", Value: nilIfEmpty(course)}}
	if batch != "" {
		filters = append(filters, store.Filter{Field: "batch_name", Op: "=", Value: batch})
	} else {
		filters = append(filters, store.Filter{Field: "batch_name", Op: "is", Value: "not set"})
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: doctype, Fields: []string{"name"}, Filters: filters, Limit: 1})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].Name(), nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func saveEvaluationDetails(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	act := actor.From(ctx)
	if err := common.OnlyFor(act, common.RoleEvaluator, common.RoleModerator); err != nil {
		return nil, err
	}
	member, course, batch := a.String("member"), a.String("course"), a.String("batch_name")
	assigned := getEvaluator(ctx, p, course, batch)
	if !access.HasModeratorRole(ctx, p.Model.DB(ctx), act.User) && act.User != assigned {
		return nil, compat.Permission("You are not the assigned evaluator for this course and batch.")
	}
	evaluator := assigned
	if evaluator == "" {
		evaluator = act.User
	}
	details := document.Doc{"date": a.String("date_value"), "start_time": a.String("start_time"), "end_time": a.String("end_time"),
		"status": a.String("status"), "rating": a.Float("rating", 0) / 5, "summary": optStr(a, "summary"), "batch_name": nilIfEmpty(batch)}
	var out any
	err := p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		lockMember(ctx, p, member)
		name, err := findForMember(ctx, p, "LMS Certificate Evaluation", member, course, batch)
		if err != nil {
			return err
		}
		if name != "" {
			out = name
			return p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Certificate Evaluation", name, details)
		}
		details["doctype"] = "LMS Certificate Evaluation"
		details["member"], details["course"], details["evaluator"] = member, course, evaluator
		doc, err := p.Model.Insert(ctx, details)
		if err != nil {
			return err
		}
		out = doc.Name()
		return nil
	})
	return out, err
}

func saveCertificateDetails(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	act := actor.From(ctx)
	if err := common.OnlyFor(act, common.RoleEvaluator, common.RoleModerator); err != nil {
		return nil, err
	}
	member, course, batch := a.String("member"), a.String("course"), a.String("batch_name")
	if !access.HasModeratorRole(ctx, p.Model.DB(ctx), act.User) && !evaluatesCertificate(ctx, p, course, batch, member, act.User) {
		return nil, compat.Permission("You are not the assigned evaluator for this course and batch.")
	}
	evaluator := getEvaluator(ctx, p, course, batch)
	if evaluator == "" {
		evaluator = act.User
	}
	published := true
	if a.Has("published") {
		published = a.Bool("published")
	}
	details := document.Doc{"published": boolInt(published), "issue_date": a.String("issue_date"), "expiry_date": optStr(a, "expiry_date"),
		"template": a.String("template"), "batch_name": nilIfEmpty(batch)}
	var out any
	err := p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		lockMember(ctx, p, member)
		name, err := findForMember(ctx, p, "LMS Certificate", member, course, batch)
		if err != nil {
			return err
		}
		if name != "" {
			out = name
			return p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Certificate", name, details)
		}
		details["doctype"] = "LMS Certificate"
		details["member"], details["course"], details["evaluator"] = member, nilIfEmpty(course), evaluator
		doc, err := p.Model.Insert(ctx, details)
		if err != nil {
			return err
		}
		out = doc.Name()
		return nil
	})
	return out, err
}

// createLMSCertificate ports lms_certificate_evaluation.create_lms_certificate (get_mapped_doc).
func createLMSCertificate(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	source, ok := a["source_name"].(string)
	if !ok {
		return nil, compat.Validation("Evaluation must be a string.")
	}
	act := actor.From(ctx)
	q := p.Model.DB(ctx)
	ev, err := p.Store.Get(ctx, q, "LMS Certificate Evaluation", source)
	if err != nil && !model.IsNotFound(err) {
		return nil, err
	}
	if ev == nil {
		ev = document.Doc{}
	}
	if !isEvaluationAdmin(act) && ev.Str("evaluator") != act.User {
		return nil, compat.Permission("You are not the assigned evaluator for this evaluation.")
	}
	target := document.Doc{"doctype": "LMS Certificate", "course": ev["course"], "batch_name": ev["batch_name"]}
	if a.Has("target_doc") {
		if err := a.JSON("target_doc", &target); err != nil {
			return nil, err
		}
	}
	if !p.Perm.Can(ctx, act, "LMS Certificate", "create", target) {
		return nil, compat.Permission("Insufficient Permission for LMS Certificate")
	}
	if ev.Name() == "" {
		return nil, compat.NotFound("LMS Certificate Evaluation %s not found", source)
	}
	return mapDoc(ctx, p, ev, target), nil
}

// mapDoc ports frappe.model.mapper.get_mapped_doc for a same-named field mapping:
// a new target document seeded with target, then every target field the source has.
func mapDoc(ctx context.Context, p *platform.Platform, source, target document.Doc) document.Doc {
	doctype := target.Str("doctype")
	out := newDocDict(ctx, p, doctype)
	for k, v := range target {
		out[k] = v
	}
	dt, err := p.Store.Meta(doctype)
	if err != nil {
		return out
	}
	for _, f := range dt.DataFields() {
		if v, ok := source[f.Fieldname]; ok && v != nil {
			out[f.Fieldname] = v
		}
	}
	out["doctype"] = doctype
	return out
}

// optStr is the argument as a string, or nil when absent/null (Python None).
func optStr(a compat.Args, k string) any {
	if !a.Has(k) {
		return nil
	}
	return a.String(k)
}

// selectDefaults gives empty Select fields their first option, as Frappe's insert does.
func selectDefaults(p *platform.Platform, d document.Doc) {
	dt, err := p.Store.Meta(d.Doctype())
	if err != nil {
		return
	}
	for _, f := range dt.DataFields() {
		if f.Fieldtype != "Select" || d.Str(f.Fieldname) != "" || f.DefaultString() != "" {
			continue
		}
		if opt := strings.SplitN(f.Options, "\n", 2)[0]; opt != "" {
			d[f.Fieldname] = opt
		}
	}
}
