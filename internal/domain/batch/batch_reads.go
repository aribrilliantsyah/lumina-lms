package batch

import (
	"context"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	defaultPageLength = 24
	maxPageLength     = 120
)

var batchListFields = []string{"name", "title", "description", "seat_count", "paid_batch", "amount", "amount_usd",
	"currency", "start_date", "end_date", "start_time", "end_time", "timezone", "published", "category"}

var batchDetailFields = []string{"name", "title", "description", "batch_details", "batch_details_raw", "start_date",
	"end_date", "start_time", "end_time", "seat_count", "published", "amount", "amount_usd", "currency", "paid_batch",
	"evaluation_end_date", "allow_self_enrollment", "certification", "certificate_template", "evaluation", "timezone", "category",
	"zoom_account", "conferencing_provider", "google_meet_account", "video_link"}

func registerBatchReads(p *platform.Platform) {
	p.Methods.AddGuest("lms.lms.utils.get_batches", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatches(common.Ctx(c), p, a)
	})
	p.Methods.AddGuest("lms.lms.utils.get_batch_count", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatchCount(common.Ctx(c), p, a)
	})
	p.Methods.AddGuest("lms.lms.utils.get_batch_details", func(c *echo.Context, a compat.Args) (any, error) {
		d, err := getBatchDetails(common.Ctx(c), p, a.String("batch"))
		if d == nil && err == nil {
			return map[string]any{}, nil
		}
		return d, err
	})
	p.Methods.Add("lms.lms.api.get_my_batches", func(c *echo.Context, a compat.Args) (any, error) {
		return getMyBatches(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.get_created_batches", func(c *echo.Context, a compat.Args) (any, error) {
		return getCreatedBatches(common.Ctx(c), p)
	})
}

func guestAllowed(ctx context.Context, p *platform.Platform) bool {
	return access.GuestAccessAllowed(ctx, p.Store, p.Model.DB(ctx), actor.From(ctx).User)
}

// canListUnpublished ports utils.can_list_unpublished.
func canListUnpublished(a actor.Actor) bool {
	return !a.IsGuest() && (a.HasRole(roleModerator) || a.IsSystemManager())
}

// batchFilters parses the caller's filters and applies update_batch_filters +
// restrict_to_published. It also returns the raw start_date filter operator.
func batchFilters(ctx context.Context, p *platform.Platform, a compat.Args) ([]store.Filter, string, error) {
	raw := map[string]any{}
	if a.Has("filters") {
		if err := a.JSON("filters", &raw); err != nil {
			return nil, "", compat.Validation("Invalid filters")
		}
	}
	if raw == nil {
		raw = map[string]any{}
	}
	selfScoped := compat.Truthy(raw["created"]) || compat.Truthy(raw["enrolled"])
	user := actor.From(ctx).User
	var extra []store.Filter
	if compat.Truthy(raw["enrolled"]) {
		batches, err := p.Store.Pluck(ctx, p.Model.DB(ctx), "LMS Batch Enrollment", "batch", store.Eq(map[string]any{"member": user}))
		if err != nil {
			return nil, "", err
		}
		vals := make([]any, len(batches))
		for i, b := range batches {
			vals[i] = b
		}
		extra = append(extra, store.Filter{Field: "name", Op: "in", Value: vals})
	}
	delete(raw, "enrolled")
	if !selfScoped && !canListUnpublished(actor.From(ctx)) {
		raw["published"] = 1
	}
	batchType := ""
	if sd, ok := raw["start_date"].([]any); ok && len(sd) > 0 {
		op := document.ToString(sd[0])
		switch {
		case strings.Contains(op, ">"):
			batchType = "upcoming"
		case strings.Contains(op, "<"):
			batchType = "archived"
		}
	}
	dt, err := p.Store.Meta("LMS Batch")
	if err != nil {
		return nil, "", err
	}
	filters, err := store.ParseFilters(dt, raw)
	if err != nil {
		return nil, "", err
	}
	return append(filters, extra...), batchType, nil
}

func resolvePageLength(a compat.Args) int {
	n := a.Int("limit_page_length", 0)
	if n == 0 {
		n = defaultPageLength
	}
	return min(max(n, 1), maxPageLength)
}

// nowClock returns today's date and the current time of day in the site timezone.
func nowClock(ctx context.Context, p *platform.Platform) (string, time.Duration) {
	now := time.Now().In(systemTimezone(ctx, p))
	return now.Format("2006-01-02"), time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute + time.Duration(now.Second())*time.Second
}

// hasStartedToday ports utils.has_started_today.
func hasStartedToday(ctx context.Context, p *platform.Platform, b document.Doc) bool {
	today, now := nowClock(ctx, p)
	if dateStr(b["start_date"]) != today {
		return false
	}
	t, _ := timeOf(b["start_time"])
	return t < now
}

// getBatches ports utils.get_batches.
func getBatches(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	if !guestAllowed(ctx, p) {
		return []any{}, nil
	}
	filters, batchType, err := batchFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	orderBy := a.String("order_by")
	if orderBy == "" {
		orderBy = "start_date"
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Batch", Fields: batchListFields,
		Filters: filters, OrderBy: orderBy, Start: a.Int("start", 0), Limit: resolvePageLength(a)})
	if err != nil {
		return nil, err
	}
	today, _ := nowClock(ctx, p)
	out := make([]document.Doc, 0, len(rows))
	for _, b := range rows {
		started := hasStartedToday(ctx, p, b)
		if batchType == "upcoming" && started {
			continue
		}
		if batchType == "archived" && dateStr(b["start_date"]) == today && !started {
			continue
		}
		out = append(out, b)
	}
	for _, b := range out {
		if err := batchCardDetails(ctx, p, b); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// batchCardDetails ports utils.get_batch_card_details for one batch.
func batchCardDetails(ctx context.Context, p *platform.Platform, b document.Doc) error {
	b["instructors"] = getInstructors(ctx, p, "LMS Batch", b.Name())
	var students int64
	_ = p.Model.DB(ctx).QueryRow(ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1`, b.Name()).Scan(&students)
	if seats := b.Int("seat_count"); seats != 0 {
		b["seats_left"] = seats - students
	}
	return applyBatchPrice(ctx, p, b)
}

func applyBatchPrice(ctx context.Context, p *platform.Platform, b document.Doc) error {
	today, _ := nowClock(ctx, p)
	if !b.Bool("paid_batch") || dateStr(b["start_date"]) < today {
		return nil
	}
	amount, currency, err := checkMulticurrency(ctx, p, b.Float("amount"), b.Str("currency"), b.Float("amount_usd"))
	if err != nil {
		return err
	}
	b["amount"], b["currency"] = amount, currency
	b["price"] = fmtMoney(ctx, p, amount, currency)
	return nil
}

// getBatchCount ports utils.get_batch_count.
func getBatchCount(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	if !guestAllowed(ctx, p) {
		return 0, nil
	}
	filters, batchType, err := batchFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	q := p.Model.DB(ctx)
	total, err := p.Store.Count(ctx, q, store.ListQuery{Doctype: "LMS Batch", Filters: filters})
	if err != nil {
		return nil, err
	}
	if batchType != "" {
		today, now := nowClock(ctx, p)
		op := "<"
		if batchType == "archived" {
			op = ">="
		}
		decided := append(append([]store.Filter{}, filters...),
			store.Filter{Field: "start_date", Op: "=", Value: today},
			store.Filter{Field: "start_time", Op: op, Value: compat.FormatTime(now)})
		n, err := p.Store.Count(ctx, q, store.ListQuery{Doctype: "LMS Batch", Filters: decided})
		if err != nil {
			return nil, err
		}
		total -= n
	}
	return total, nil
}

// getBatchDetails ports utils.get_batch_details; nil means {}.
func getBatchDetails(ctx context.Context, p *platform.Platform, batch string) (document.Doc, error) {
	if !guestAllowed(ctx, p) {
		return nil, nil
	}
	q := p.Model.DB(ctx)
	user := actor.From(ctx).User
	students, err := p.Store.Pluck(ctx, q, "LMS Batch Enrollment", "member", store.Eq(map[string]any{"batch": batch}))
	if err != nil {
		return nil, err
	}
	isAdmin := access.CanModifyBatch(ctx, q, batch, user)
	enrolled := false
	for _, s := range students {
		if s == user {
			enrolled = true
		}
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Batch", Fields: batchDetailFields,
		Filters: store.Eq(map[string]any{"name": batch}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if isAdmin || enrolled {
			return nil, compat.Validation("LMS Batch %s not found", batch)
		}
		return nil, nil
	}
	d := rows[0]
	if !d.Bool("published") && !isAdmin && !enrolled {
		return nil, nil
	}
	d["instructors"] = getInstructors(ctx, p, "LMS Batch", batch)
	today, now := nowClock(ctx, p)
	start := dateStr(d["start_date"])
	accept := start > today
	if !accept && start == today {
		if t, ok := timeOf(d["start_time"]); ok && t > now {
			accept = true
		}
	}
	d["accept_enrollments"] = accept
	if d["courses"], err = p.Store.List(ctx, q, store.ListQuery{Doctype: "Batch Course", Fields: []string{"course", "title", "evaluator"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "idx"}); err != nil {
		return nil, err
	}
	if d["assessments"], err = p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Assessment", Fields: []string{"assessment_name", "assessment_type"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "idx"}); err != nil {
		return nil, err
	}
	if isAdmin {
		d["students"] = students
	} else if enrolled {
		d["students"] = []string{user}
	}
	if err := applyBatchPrice(ctx, p, d); err != nil {
		return nil, err
	}
	if seats := d.Int("seat_count"); seats != 0 {
		d["seats_left"] = seats - int64(len(students))
	}
	return d, nil
}

// getMyBatches ports api.get_my_batches.
func getMyBatches(ctx context.Context, p *platform.Platform) (any, error) {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Batch Enrollment", Fields: []string{"batch"},
		Filters: store.Eq(map[string]any{"member": actor.From(ctx).User}), OrderBy: "creation desc", Limit: 4})
	if err != nil {
		return nil, err
	}
	var batches []string
	for _, r := range rows {
		batches = append(batches, r.Str("batch"))
	}
	if len(batches) == 0 {
		today, _ := nowClock(ctx, p)
		up, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Batch", Fields: []string{"name"},
			Filters: []store.Filter{{Field: "published", Op: "=", Value: 1}, {Field: "start_date", Op: ">=", Value: today}},
			OrderBy: "start_date asc", Limit: 4})
		if err != nil {
			return nil, err
		}
		for _, r := range up {
			batches = append(batches, r.Name())
		}
	}
	out := []document.Doc{}
	for _, b := range batches {
		d, err := getBatchDetails(ctx, p, b)
		if err != nil {
			return nil, err
		}
		if len(d) > 0 {
			out = append(out, d)
		}
	}
	return out, nil
}

// getCreatedBatches ports api.get_created_batches.
func getCreatedBatches(ctx context.Context, p *platform.Platform) (any, error) {
	today, _ := nowClock(ctx, p)
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT b.name FROM course_instructor ci JOIN lms_batch b ON ci.parent = b.name
		WHERE ci.instructor = $1 AND b.start_date >= $2::date GROUP BY b.name, b.start_date ORDER BY b.start_date ASC LIMIT 4`,
		actor.From(ctx).User, today)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			names = append(names, n)
		}
	}
	rows.Close()
	out := []any{}
	for _, n := range names {
		d, err := getBatchDetails(ctx, p, n)
		if err != nil {
			return nil, err
		}
		if d == nil {
			out = append(out, map[string]any{})
		} else {
			out = append(out, d)
		}
	}
	return out, nil
}
