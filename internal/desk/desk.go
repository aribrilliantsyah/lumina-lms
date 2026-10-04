// Package desk replaces the Frappe framework endpoints the SPA calls.
package desk

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// Register adds framework replacement methods.
func Register(p *platform.Platform) {
	r := p.Methods
	m := p.Model
	r.Add("frappe.apps.get_apps", func(*echo.Context, compat.Args) (any, error) { return []any{}, nil })
	r.AddGuest("frappe.utils.telemetry.pulse.client.boot_config", func(*echo.Context, compat.Args) (any, error) {
		return map[string]any{"enabled": false}, nil
	})
	r.Add("frappe.geo.country_info.get_country_timezone_info", func(*echo.Context, compat.Args) (any, error) {
		return map[string]any{"country_info": map[string]any{}, "all_timezones": AllTimezones()}, nil
	})
	r.Add("frappe.desk.search.search_link", func(c *echo.Context, a compat.Args) (any, error) {
		return SearchLink(c, m, a)
	})
	r.Add("frappe.desk.doctype.notification_log.notification_log.mark_as_read", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		ac := actor.From(ctx)
		name := a.String("docname")
		d, err := m.Store.Get(ctx, m.DB(ctx), "Notification Log", name)
		if err != nil {
			return nil, err
		}
		if d.Str("for_user") != ac.User {
			return nil, compat.Permission("Not permitted")
		}
		return nil, m.Store.SetValue(ctx, m.DB(ctx), "Notification Log", name, document.Doc{"read": 1})
	})
	r.Add("frappe.desk.doctype.notification_log.notification_log.mark_all_as_read", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		_, err := m.DB(ctx).Exec(ctx, `UPDATE notification_log SET read = 1 WHERE for_user = $1 AND read = 0`, actor.From(ctx).User)
		return nil, err
	})
	r.Add("frappe.onboarding.get_onboarding_status", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		v, err := m.Store.Value(ctx, m.DB(ctx), "User", actor.From(ctx).User, "onboarding_status")
		out := map[string]any{}
		if err == nil {
			if s := document.ToString(v); s != "" {
				_ = json.Unmarshal([]byte(s), &out)
			}
		}
		// A step is done when what it asks for exists, however it was made
		// (outline button, form, import, API). Stored ticks still count, so
		// a skipped step stays skipped.
		out["learning_onboarding_status"] = mergeLearningSteps(out["learning_onboarding_status"], learningFacts(ctx, m))
		return out, nil
	})
	r.Add("frappe.onboarding.update_user_onboarding_status", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		user := actor.From(ctx).User
		app := a.String("appName")
		if app == "" {
			return nil, compat.Validation("appName is required")
		}
		var steps any
		if err := a.JSON("steps", &steps); err != nil {
			return nil, compat.Validation("Invalid steps")
		}
		v, _ := m.Store.Value(ctx, m.DB(ctx), "User", user, "onboarding_status")
		cur := map[string]any{}
		if s := document.ToString(v); s != "" {
			_ = json.Unmarshal([]byte(s), &cur)
		}
		cur[app+"_onboarding_status"] = steps
		b, _ := json.Marshal(cur)
		return nil, m.Store.SetValue(ctx, m.DB(ctx), "User", user, document.Doc{"onboarding_status": string(b)})
	})
}

// SearchLink implements frappe.desk.search.search_link.
func SearchLink(c *echo.Context, m *model.Model, a compat.Args) (any, error) {
	ctx := c.Request().Context()
	doctype := a.String("doctype")
	dt, err := m.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	ac := actor.From(ctx)
	if !m.Perm.CanDoctype(ac, doctype, perm.Read) && !m.Perm.CanDoctype(ac, doctype, perm.Select) {
		return nil, compat.Permission("No permission for %s", doctype)
	}
	txt := strings.TrimSpace(a.String("txt"))
	limit := a.Int("page_length", 10)
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	filters, err := store.ParseFilters(dt, a.Raw("filters"))
	if err != nil {
		return nil, err
	}
	searchCols := []string{"name"}
	if dt.TitleField != "" && dt.HasColumn(dt.TitleField) {
		searchCols = append(searchCols, dt.TitleField)
	}
	for _, s := range strings.Split(dt.SearchFields, ",") {
		s = strings.TrimSpace(s)
		if s != "" && dt.HasColumn(s) && s != dt.TitleField {
			searchCols = append(searchCols, s)
		}
	}
	lq := store.ListQuery{Doctype: doctype, Fields: append([]string{}, searchCols...), Filters: filters, Limit: limit}
	if names := a.Raw("names"); names != nil {
		lq.Filters = append(lq.Filters, store.Filter{Field: "name", Op: "in", Value: names})
	}
	if txt != "" {
		or := sq.Or{}
		for _, col := range searchCols {
			or = append(or, sq.Expr(store.QI(dt.Table())+"."+store.QI(col)+"::text ILIKE ?", "%"+txt+"%"))
		}
		lq.Where = or
	}
	if dt.HasColumn("enabled") && doctype == "User" {
		lq.Filters = append(lq.Filters, store.Filter{Field: "enabled", Op: "=", Value: 1})
	}
	if dt.TitleField != "" && dt.HasColumn(dt.TitleField) {
		lq.OrderBy = dt.TitleField + " asc"
	} else {
		lq.OrderBy = "name asc"
	}
	rows, err := m.List(model.Sudo(ctx), lq)
	if err != nil {
		return nil, err
	}
	// apply permission query conditions for non-admins
	if !ac.IsAdmin() {
		w, err := m.Perm.ListWhere(ctx, ac, doctype)
		if err != nil && m.Perm.CanDoctype(ac, doctype, perm.Select) {
			w, err = nil, nil
		}
		if err != nil {
			return nil, err
		}
		if w != nil {
			lq.Where = andW(lq.Where, w)
			rows, err = m.List(model.Sudo(ctx), lq)
			if err != nil {
				return nil, err
			}
		}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		item := map[string]any{"value": r.Name()}
		if dt.TitleField != "" && r.Str(dt.TitleField) != "" {
			item["label"] = r.Str(dt.TitleField)
		}
		var desc []string
		for _, col := range searchCols[1:] {
			if col == dt.TitleField {
				continue
			}
			if v := r.Str(col); v != "" {
				desc = append(desc, v)
			}
		}
		if len(desc) > 0 {
			item["description"] = strings.Join(desc, ", ")
		}
		out = append(out, item)
	}
	return out, nil
}

func andW(a, b sq.Sqlizer) sq.Sqlizer {
	if a == nil {
		return b
	}
	return sq.And{a, b}
}

var tzOnce []string

// AllTimezones returns IANA zone names.
func AllTimezones() []string {
	if tzOnce != nil {
		return tzOnce
	}
	out := make([]string, 0, len(commonZones))
	for _, z := range commonZones {
		if _, err := time.LoadLocation(z); err == nil {
			out = append(out, z)
		}
	}
	sort.Strings(out)
	tzOnce = out
	return out
}

// learningSteps is the order of the Getting started checklist (AppSidebar.vue).
var learningSteps = []struct{ name, query string }{
	{"create_first_course", `SELECT EXISTS(SELECT 1 FROM lms_course)`},
	{"create_first_chapter", `SELECT EXISTS(SELECT 1 FROM course_chapter)`},
	{"create_first_lesson", `SELECT EXISTS(SELECT 1 FROM course_lesson)`},
	{"create_first_quiz", `SELECT EXISTS(SELECT 1 FROM lms_quiz)`},
	{"invite_students", `SELECT EXISTS(SELECT 1 FROM "user" u WHERE u.name NOT IN ('Administrator','Guest')
		AND EXISTS(SELECT 1 FROM has_role r WHERE r.parent = u.name AND r.role = 'LMS Student')
		AND NOT EXISTS(SELECT 1 FROM has_role r WHERE r.parent = u.name AND r.role = 'System Manager'))`},
	{"create_first_batch", `SELECT EXISTS(SELECT 1 FROM lms_batch)`},
	{"add_batch_student", `SELECT EXISTS(SELECT 1 FROM lms_batch_enrollment)`},
	{"add_batch_course", `SELECT EXISTS(SELECT 1 FROM batch_course)`},
}

func learningFacts(ctx context.Context, m *model.Model) map[string]bool {
	done := map[string]bool{}
	for _, s := range learningSteps {
		var ok bool
		if err := m.DB(ctx).QueryRow(ctx, s.query).Scan(&ok); err == nil {
			done[s.name] = ok
		}
	}
	return done
}

// mergeLearningSteps returns the checklist in its canonical order with every
// step completed that is stored as completed or exists in the data.
func mergeLearningSteps(stored any, facts map[string]bool) []map[string]any {
	prev := map[string]bool{}
	if list, ok := stored.([]any); ok {
		for _, it := range list {
			if row, ok := it.(map[string]any); ok {
				prev[document.ToString(row["name"])] = compat.Truthy(row["completed"])
			}
		}
	}
	out := make([]map[string]any, 0, len(learningSteps))
	for _, s := range learningSteps {
		out = append(out, map[string]any{"name": s.name, "completed": prev[s.name] || facts[s.name]})
	}
	return out
}
