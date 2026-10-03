package payment

import (
	"context"
	"log/slog"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// couponTargetDoctypes are the doctypes a coupon item may point at.
var couponTargetDoctypes = []string{"LMS Course", "LMS Batch"}

type target struct{ doctype, name string }

func registerCoupon(p *platform.Platform) {
	p.Perm.RegisterHasPermission("LMS Coupon", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return couponHasPermission(ctx, p, a, doc, doc.Str("creation") == "")
	})
	p.Perm.RegisterQueryCondition("LMS Coupon", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return couponQueryConditions(a), nil
	})
	// The model checks "create" against an empty placeholder document, so the
	// incoming items are checked here (Frappe runs has_permission on the full doc).
	// An actor without a role grant can only get here through a sudo insert
	// (ignore_permissions), which Frappe does not check either.
	p.Hooks.On("LMS Coupon", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if !p.Perm.CanDoctype(hc.Actor, "LMS Coupon", perm.Create) {
			return nil
		}
		if !couponHasPermission(hc.Ctx, p, hc.Actor, hc.Doc, true) {
			return compat.Permission("No permission for LMS Coupon")
		}
		return nil
	})
	p.Hooks.On("LMS Coupon", hooks.Validate, validateCoupon)
}

func unrestrictedCouponAccess(a actor.Actor) bool {
	return a.IsSystemManager() || a.HasRole("Moderator")
}

// couponHasPermission ports permissions.coupon_has_permission: a coupon belongs to
// whoever authors every course/batch its items name.
func couponHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, isNew bool) bool {
	if unrestrictedCouponAccess(a) {
		return true
	}
	targets := map[target]bool{}
	for _, it := range document.ToDocs(doc["applicable_items"]) {
		if isNew && it.Str("reference_name") == "" {
			continue // a half-filled row defers to the mandatory check
		}
		targets[target{it.Str("reference_doctype"), it.Str("reference_name")}] = true
	}
	if !isNew && doc.Name() != "" {
		for t := range storedCouponTargets(ctx, p, doc.Name()) {
			targets[t] = true
		}
	}
	if len(targets) == 0 {
		return isNew
	}
	authored := authoredCouponTargets(ctx, p, targets, a.User)
	for t := range targets {
		if !authored[t] {
			slog.Warn("Coupon denied", "user", a.User, "coupon", doc.Name(), "target", t.doctype+"/"+t.name)
			return false
		}
	}
	return true
}

// storedCouponTargets reads the rows as the database holds them, so a write cannot
// repoint someone else's coupon at the caller's own course.
func storedCouponTargets(ctx context.Context, p *platform.Platform, coupon string) map[target]bool {
	out := map[target]bool{}
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT coalesce(reference_doctype,''), coalesce(reference_name,'')
		FROM lms_coupon_item WHERE parent = $1 AND parenttype = 'LMS Coupon'`, coupon)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t target
		if rows.Scan(&t.doctype, &t.name) == nil {
			out[t] = true
		}
	}
	return out
}

// taughtSQL selects names of existing `doctype` rows the user instructs (joining
// the parent drops Course Instructor rows a deleted course/batch left behind).
func taughtSQL(doctype string) string {
	return `SELECT ci.parent FROM course_instructor ci JOIN ` + store.QI(tableOf(doctype)) +
		` t ON t.name = ci.parent WHERE ci.instructor = ? AND ci.parenttype = '` + doctype + `'`
}

func tableOf(doctype string) string {
	return strings.ToLower(strings.ReplaceAll(doctype, " ", "_"))
}

func authoredCouponTargets(ctx context.Context, p *platform.Platform, targets map[target]bool, user string) map[target]bool {
	out := map[target]bool{}
	for _, dt := range couponTargetDoctypes {
		var names []string
		for t := range targets {
			if t.doctype == dt && t.name != "" {
				names = append(names, t.name)
			}
		}
		if len(names) == 0 {
			continue
		}
		rows, err := p.Model.DB(ctx).Query(ctx, `SELECT ci.parent FROM course_instructor ci JOIN `+store.QI(tableOf(dt))+
			` t ON t.name = ci.parent WHERE ci.instructor = $1 AND ci.parenttype = $2 AND ci.parent = ANY($3)`, user, dt, names)
		if err != nil {
			continue
		}
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				out[target{dt, n}] = true
			}
		}
		rows.Close()
	}
	return out
}

// couponQueryConditions ports permissions.coupon_query_conditions. A coupon with no
// items forms no group and is not listed.
func couponQueryConditions(a actor.Actor) sq.Sqlizer {
	if unrestrictedCouponAccess(a) {
		return nil
	}
	return sq.Expr(`"lms_coupon"."name" IN (SELECT i.parent FROM lms_coupon_item i WHERE i.parenttype = 'LMS Coupon'
		GROUP BY i.parent HAVING count(i.name) = sum(CASE
			WHEN i.reference_doctype = 'LMS Course' AND i.reference_name IN (`+taughtSQL("LMS Course")+`) THEN 1
			WHEN i.reference_doctype = 'LMS Batch' AND i.reference_name IN (`+taughtSQL("LMS Batch")+`) THEN 1
			ELSE 0 END))`, a.User, a.User)
}

// validateCoupon ports LMSCoupon.validate.
func validateCoupon(hc *hooks.Ctx) error {
	d := hc.Doc
	if code := d.Str("code"); code != "" {
		d["code"] = strings.ToUpper(strings.TrimSpace(code))
	}
	if d.Bool("enabled") {
		if exp := d.Str("expires_on"); exp != "" && exp[:min(10, len(exp))] < time.Now().Format("2006-01-02") {
			return compat.Validation("Expiry date cannot be in the past")
		}
	}
	items := document.ToDocs(d["applicable_items"])
	if len(items) == 0 {
		return compat.Validation("At least one applicable item is required")
	}
	for i, it := range items {
		if it.Str("reference_doctype") == "" || it.Str("reference_name") == "" {
			return compat.Mandatory("Error: Value missing for LMS Coupon Item, Row %d: Reference Name", i+1)
		}
	}
	if v, ok := d["usage_limit"]; ok && v != nil && v != "" && document.ToInt(v) < 0 {
		return compat.Validation("Usage limit cannot be negative")
	}
	return nil
}
