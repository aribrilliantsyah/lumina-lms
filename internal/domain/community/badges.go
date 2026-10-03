package community

import (
	"context"
	"encoding/json"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	badgeDT      = "LMS Badge"
	assignmentDT = "LMS Badge Assignment"
	manualEvent  = "Manual Assignment"
)

var badgeAdmins = []string{common.RoleModerator, common.RoleInstructor, common.RoleEvaluator}

func registerBadges(p *platform.Platform) {
	p.Hooks.On(badgeDT, hooks.OnUpdate, func(hc *hooks.Ctx) error { return validateBadgeCondition(hc.Doc) })
	p.Hooks.On(assignmentDT, hooks.Validate, func(hc *hooks.Ctx) error { return validateAssignment(p, hc) })
	// doc_events "*" on_change: process_badges. OnUpdate also fires right after insert.
	p.Hooks.On("*", hooks.OnUpdate, func(hc *hooks.Ctx) error { return processBadges(p, hc) })

	p.Methods.Add("lms.lms.api.get_badges", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if !hasLMSRole(common.Actor(c)) {
			return nil, compat.Permission("You do not have permission to access badges.")
		}
		return p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: assignmentDT,
			Fields:  []string{"name", "member", "badge", "badge_image", "badge_description", "issued_on"},
			Filters: store.Eq(map[string]any{"member": a.String("member")}), OrderBy: "creation desc"})
	})
	p.Methods.Add("lms.lms.doctype.lms_badge.lms_badge.assign_badge", func(c *echo.Context, a compat.Args) (any, error) {
		return assignBadge(common.Ctx(c), p, a.String("badge_name"))
	})
}

// hasLMSRole ports utils.has_lms_role for the session user.
func hasLMSRole(a actor.Actor) bool { return a.HasAnyRole(lmsRoles...) }

// validateBadgeCondition ports LMSBadge.on_update.
func validateBadgeCondition(d document.Doc) error {
	cond := d.Str("condition")
	if cond == "" {
		return nil
	}
	if d.Str("event") == manualEvent {
		if !json.Valid([]byte(cond)) {
			return compat.Validation("Condition must be in valid JSON format.")
		}
		return nil
	}
	if _, err := parseCondition(cond); err != nil {
		return compat.Validation("Condition must be valid python code.")
	}
	return nil
}

func badgeRow(ctx context.Context, p *platform.Platform, name string) document.Doc {
	rows, _ := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: badgeDT,
		Fields:  []string{"name", "event", "reference_doctype", "condition", "user_field", "grant_only_once", "enabled"},
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

// validateAssignment ports LMSBadgeAssignment.validate.
func validateAssignment(p *platform.Platform, hc *hooks.Ctx) error {
	ctx, d := hc.Ctx, hc.Doc
	badge := badgeRow(ctx, p, d.Str("badge"))
	if badge == nil {
		return nil
	}
	if badge.Bool("grant_only_once") {
		n, err := count(ctx, p, `SELECT count(*) FROM lms_badge_assignment WHERE badge = $1 AND member = $2 AND name IS DISTINCT FROM $3`,
			d.Str("badge"), d.Str("member"), d.Name())
		if err != nil {
			return err
		}
		if n > 0 {
			return compat.Validation("Badge %s has already been assigned to this %s.", d.Str("badge"), d.Str("member"))
		}
	}
	if err := validateBadgeCriteria(ctx, p, hc, badge); err != nil {
		return err
	}
	if badge.Str("event") == manualEvent && !hc.Actor.HasAnyRole(badgeAdmins...) {
		return compat.Validation("You must be an Admin to assign badges to users.")
	}
	return nil
}

func validateBadgeCriteria(ctx context.Context, p *platform.Platform, hc *hooks.Ctx, badge document.Doc) error {
	d := hc.Doc
	changed := hc.IsNew || hc.Old == nil || hc.Old.Str("badge") != d.Str("badge")
	if !badge.Bool("enabled") && changed {
		return compat.Validation("Badge %s is disabled.", d.Str("badge"))
	}
	refDT, userField, cond := badge.Str("reference_doctype"), badge.Str("user_field"), badge.Str("condition")
	if refDT == "" || userField == "" || cond == "" {
		return nil
	}
	dt, ok := p.Reg.Get(refDT)
	if ok && dt.HasColumn(userField) {
		docs, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: refDT, Fields: []string{"*"},
			Filters: store.Eq(map[string]any{userField: d.Str("member")})})
		if err != nil {
			return err
		}
		for _, doc := range docs {
			if evalCondition(doc, cond) {
				return nil
			}
		}
	}
	return compat.Validation("Member does not meet the criteria for the badge %s.", d.Str("badge"))
}

// award ports lms_badge.award; checkOnce mirrors whether the caller's badge dict carried grant_only_once.
func award(ctx context.Context, p *platform.Platform, badge document.Doc, member string, checkOnce bool) (string, error) {
	if checkOnce && badge.Bool("grant_only_once") {
		n, err := count(ctx, p, `SELECT count(*) FROM lms_badge_assignment WHERE badge = $1 AND member = $2`, badge.Name(), member)
		if err != nil || n > 0 {
			return "", err
		}
	}
	out, err := p.Model.Insert(ctx, document.Doc{"doctype": assignmentDT, "badge": badge.Name(), "member": member,
		"issued_on": compat.Date(time.Now())})
	if err != nil {
		return "", err
	}
	return out.Name(), nil
}

// processBadges ports process_badges / LMSBadge.apply for every saved document.
func processBadges(p *platform.Platform, hc *hooks.Ctx) error {
	doctype := hc.Doc.Doctype()
	if doctype == "" {
		return nil
	}
	ctx := hc.Ctx
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: badgeDT,
		Fields:  []string{"name", "event", "condition", "user_field", "grant_only_once"},
		Filters: store.Eq(map[string]any{"reference_doctype": doctype, "enabled": 1})})
	if err != nil {
		return err
	}
	for _, b := range rows {
		if b.Str("event") == "New" && !hc.IsNew {
			continue
		}
		// A document without the badge's user field cannot be awarded; skip rather than fail the save.
		if hc.Doc.Str(b.Str("user_field")) == "" || !evalCondition(hc.Doc, b.Str("condition")) {
			continue
		}
		if _, err := award(ctx, p, b, hc.Doc.Str(b.Str("user_field")), true); err != nil {
			return err
		}
	}
	return nil
}

// assignBadge ports lms_badge.assign_badge (Manual Assignment badges, JSON filter condition).
func assignBadge(ctx context.Context, p *platform.Platform, name string) (any, error) {
	if err := common.OnlyFor(actor.From(ctx), badgeAdmins...); err != nil {
		return nil, err
	}
	badge := badgeRow(ctx, p, name)
	if badge == nil {
		return nil, compat.NotFound("Badge %s not found", name)
	}
	if badge.Str("event") != manualEvent {
		return nil, nil
	}
	dt, ok := p.Reg.Get(badge.Str("reference_doctype"))
	if !ok {
		return nil, compat.Validation("DocType %s not found", badge.Str("reference_doctype"))
	}
	filters, err := store.ParseFilters(dt, badge.Str("condition"))
	if err != nil {
		return nil, err
	}
	userField := badge.Str("user_field")
	docs, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: dt.Name, Fields: []string{"name", userField}, Filters: filters})
	if err != nil {
		return nil, err
	}
	var assigned []string
	for _, d := range docs {
		n, err := award(ctx, p, badge, d.Str(userField), false)
		if err != nil {
			return nil, err
		}
		if n != "" {
			assigned = append(assigned, n)
		}
	}
	if len(assigned) > 0 {
		return "success", nil
	}
	return "failed", nil
}
