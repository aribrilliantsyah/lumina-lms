// Package desk replaces the Frappe framework endpoints the SPA calls.
package desk

import (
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
		if err != nil {
			return map[string]any{}, nil
		}
		out := map[string]any{}
		if s := document.ToString(v); s != "" {
			_ = json.Unmarshal([]byte(s), &out)
		}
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
