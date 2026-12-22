// Package shell implements the P1 LMS methods the SPA needs on every page.
package shell

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/i18n"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// PermissionDoctypes are reported by get_user_info.permissions.
var PermissionDoctypes = []string{
	"LMS Course", "Course Chapter", "Course Lesson", "LMS Batch",
	"LMS Quiz", "LMS Assignment", "LMS Program", "Job Opportunity",
}

// MaxPermissionBatch caps get_doc_permissions_many.
const MaxPermissionBatch = 200

// LegacyVisibilityFields are the old LMS Settings sidebar checks.
var LegacyVisibilityFields = []string{"courses", "batches", "certifications", "jobs", "statistics", "notifications", "programming_exercises"}

// StandardSidebarItems are the built-in sidebar rows.
var StandardSidebarItems = []string{"home", "search", "notifications", "courses", "programs", "batches",
	"certifications", "jobs", "statistics", "contact_us", "quizzes", "assignments", "programming_exercises", "certificates"}

var lmsSettingsFields = []string{
	"allow_guest_access", "prevent_skipping_videos", "contact_us_email", "contact_us_url",
	"livecode_url", "disable_pwa", "allow_job_posting", "demo_data_present", "lesson_dwell_time",
	"enforce_video_completion", "enforce_quiz_completion", "enforce_assignment_completion",
	"default_certificate_design",
}

// Register adds the shell methods.
func Register(p *platform.Platform, _ *files.Files) error {
	registerUserHooks(p)
	r := p.Methods
	r.Add("lms.lms.api.get_user_info", func(c *echo.Context, _ compat.Args) (any, error) { return UserInfo(c.Request().Context(), p) })
	r.AddGuest("lms.lms.api.get_lms_settings", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := c.Request().Context()
		s, err := p.Store.GetSingle(ctx, p.Model.DB(ctx), "LMS Settings")
		if err != nil {
			return nil, err
		}
		out := map[string]any{}
		for _, f := range lmsSettingsFields {
			out[f] = s[f]
		}
		out["is_payments_app_installed"] = true
		return out, nil
	})
	r.AddGuest("lms.lms.api.get_branding", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := c.Request().Context()
		ws, err := p.Store.GetSingle(ctx, p.Model.DB(ctx), "Website Settings")
		if err != nil {
			return nil, err
		}
		out := map[string]any{"app_name": ws["app_name"]}
		for _, f := range []string{"banner_image", "footer_logo", "favicon", "app_logo"} {
			v := ws.Str(f)
			if v == "" {
				out[f] = ws[f]
				continue
			}
			rows, _ := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "File", Fields: []string{"file_name", "file_size", "file_url"},
				Filters: store.Eq(map[string]any{"file_url": v}), Limit: 1})
			if len(rows) > 0 {
				out[f] = rows[0]
			} else {
				out[f] = nil
			}
		}
		return out, nil
	})
	r.AddGuest("lms.lms.api.get_sidebar_settings", func(c *echo.Context, _ compat.Args) (any, error) {
		return SidebarSettings(c.Request().Context(), p)
	})
	r.AddGuest("lms.lms.api.get_translations", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		lang := a.String("lang")
		if lang == "" {
			if ck, err := c.Cookie("lms_lang"); err == nil && (ck.Value == "id" || ck.Value == "en") {
				lang = ck.Value
			}
		}
		if lang == "" {
			lang = UserLanguage(ctx, p)
		}
		return i18n.Translations(lang), nil
	})
	r.AddGuest("lms.lms.api.set_user_language", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		lang := a.String("language")
		if lang != "id" && lang != "en" {
			return nil, compat.Validation("Unsupported language: %s", lang)
		}
		c.SetCookie(&http.Cookie{
			Name:     "lms_lang",
			Value:    lang,
			Path:     "/",
			MaxAge:   365 * 24 * 60 * 60,
			SameSite: http.SameSiteLaxMode,
		})
		ac := actor.From(ctx)
		if !ac.IsGuest() {
			if err := p.Store.SetValue(ctx, p.Model.DB(ctx), "User", ac.User, document.Doc{"language": lang}); err != nil {
				return nil, err
			}
		}
		return map[string]any{
			"language":     lang,
			"translations": i18n.Translations(lang),
		}, nil
	})
	r.Register(compat.Method{Name: "lms.lms.api.get_pwa_manifest", AllowGuest: true, Raw: true, Handler: func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := c.Request().Context()
		title := document.ToString(mustSingle(ctx, p, "Website Settings", "app_name"))
		if title == "" {
			title = "Lumina"
		}
		route := common.LMSRoute(p, "")
		icon := func(size, purpose string) map[string]any {
			return map[string]any{"src": "/assets/lms/frontend/manifest/manifest-icon-" + size + ".maskable.png", "sizes": size + "x" + size, "type": "image/png", "purpose": purpose}
		}
		m := map[string]any{
			"id": route, "name": title, "short_name": title,
			"description": title + " · Learning Management System",
			"start_url":   route, "scope": route, "display": "standalone", "orientation": "portrait",
			"theme_color": "#4338CA", "background_color": "#FFFFFF",
			"icons": []any{icon("192", "any"), icon("512", "any"), icon("512", "maskable")},
		}
		b, _ := json.Marshal(m)
		return nil, c.Blob(http.StatusOK, "application/manifest+json", b)
	}})
	r.Add("lms.lms.api.get_all_users", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := c.Request().Context()
		if err := common.OnlyFor(actor.From(ctx), common.RoleModerator, common.RoleInstructor, common.RoleEvaluator); err != nil {
			return nil, err
		}
		rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: []string{"name", "full_name", "user_image"},
			Filters: store.Eq(map[string]any{"enabled": 1})})
		if err != nil {
			return nil, err
		}
		out := map[string]any{}
		for _, u := range rows {
			out[u.Name()] = u
		}
		return out, nil
	})
	r.Add("lms.lms.api.get_doc_permissions_many", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		doctype := a.String("doctype")
		var names []any
		if err := a.JSON("names", &names); err != nil {
			return nil, compat.Validation("names must be a list")
		}
		if names == nil {
			return nil, compat.Validation("names must be a list")
		}
		if len(names) > MaxPermissionBatch {
			return nil, compat.Validation("At most %d documents per request", MaxPermissionBatch)
		}
		if _, ok := p.Reg.Get(doctype); !ok {
			return nil, compat.Validation("Unknown doctype")
		}
		ac := actor.From(ctx)
		out := map[string]any{}
		for _, n := range names {
			name, ok := n.(string)
			if !ok {
				continue
			}
			d, err := p.Store.Get(ctx, p.Model.DB(ctx), doctype, name)
			if err != nil {
				out[name] = map[string]any{}
				continue
			}
			perms := p.Perm.DocPermissions(ctx, ac, doctype, d)
			if perms["read"] == 1 {
				out[name] = perms
			} else {
				out[name] = map[string]any{}
			}
		}
		return out, nil
	})
	r.Add("lms.lms.api.get_notifications", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		user := actor.From(ctx).User
		var filters map[string]any
		_ = a.JSON("filters", &filters)
		f := []store.Filter{{Field: "for_user", Op: "=", Value: user}}
		if v, ok := filters["read"]; ok {
			rv := 0
			if compat.Truthy(v) {
				rv = 1
			}
			f = append(f, store.Filter{Field: "read", Op: "=", Value: rv})
		}
		rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Notification Log",
			Fields: []string{"name", "subject", "from_user", "link", "read", "creation", "type"}, Filters: f,
			OrderBy: "creation desc", Limit: 50})
		if err != nil {
			return nil, err
		}
		var senders []string
		seen := map[string]bool{}
		for _, r := range rows {
			if s := r.Str("from_user"); s != "" && !seen[s] {
				seen[s] = true
				senders = append(senders, s)
			}
		}
		users := common.UserFields(ctx, p, senders)
		for _, r := range rows {
			if u, ok := users[r.Str("from_user")]; ok {
				r["from_user_details"] = u
			} else {
				r["from_user_details"] = map[string]any{}
			}
		}
		return rows, nil
	})
	r.Add("lms.lms.onboarding.get_first_course", func(c *echo.Context, _ compat.Args) (any, error) {
		return firstName(c.Request().Context(), p, "LMS Course")
	})
	r.Add("lms.lms.onboarding.get_first_batch", func(c *echo.Context, _ compat.Args) (any, error) {
		return firstName(c.Request().Context(), p, "LMS Batch")
	})
	// Notification Log changes push a realtime ping to the recipient.
	p.Hooks.On("Notification Log", hooks.AfterCommit, func(hc *hooks.Ctx) error {
		if u := hc.Doc.Str("for_user"); u != "" {
			p.RT.PublishUser(u, "publish_lms_notifications", nil)
		}
		return nil
	})
	return nil
}

func firstName(ctx context.Context, p *platform.Platform, doctype string) (any, error) {
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: doctype, Fields: []string{"name"}, OrderBy: "creation asc", Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0].Name(), nil
}

func mustSingle(ctx context.Context, p *platform.Platform, doctype, field string) any {
	v, _ := p.Store.SingleValue(ctx, p.Model.DB(ctx), doctype, field)
	return v
}

// UserLanguage returns the language for the current actor.
func UserLanguage(ctx context.Context, p *platform.Platform) string {
	a := actor.From(ctx)
	if !a.IsGuest() {
		if v, err := p.Store.Value(ctx, p.Model.DB(ctx), "User", a.User, "language"); err == nil {
			if s := document.ToString(v); s != "" {
				return s
			}
		}
	}
	if s := document.ToString(mustSingle(ctx, p, "System Settings", "language")); s != "" {
		return s
	}
	return "id"
}

// UserInfo ports get_user_info.
func UserInfo(ctx context.Context, p *platform.Platform) (any, error) {
	a := actor.From(ctx)
	if a.IsGuest() {
		return nil, nil
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User",
		Fields:  []string{"name", "email", "enabled", "user_image", "full_name", "user_type", "username", "bio", "headline"},
		Filters: store.Eq(map[string]any{"name": a.User}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	u := rows[0]
	roles := a.Roles
	if a.IsAdmin() && a.User == "Administrator" {
		roles = append(append([]string{}, roles...), "Administrator", "System Manager")
	}
	has := func(r string) bool {
		for _, x := range roles {
			if x == r {
				return true
			}
		}
		return false
	}
	u["roles"] = roles
	u["is_instructor"] = has(common.RoleInstructor)
	u["is_moderator"] = has(common.RoleModerator)
	u["is_evaluator"] = has(common.RoleEvaluator)
	u["is_student"] = !has(common.RoleInstructor) && !has(common.RoleModerator) && !has(common.RoleEvaluator)
	u["is_fc_site"] = false
	u["is_system_manager"] = has(common.RoleSystemManager)
	u["sitename"] = p.Cfg.SiteName
	u["developer_mode"] = p.Cfg.Dev
	perms := map[string]any{}
	for _, dt := range PermissionDoctypes {
		m := map[string]int{}
		for _, pt := range []perm.PType{perm.Read, perm.Write, perm.Create, perm.Delete} {
			if p.Perm.CanDoctype(a, dt, pt) {
				m[string(pt)] = 1
			} else {
				m[string(pt)] = 0
			}
		}
		perms[dt] = m
	}
	u["permissions"] = perms
	return u, nil
}

// SidebarSettings ports get_sidebar_settings.
func SidebarSettings(ctx context.Context, p *platform.Platform) (any, error) {
	s, err := p.Store.GetSingle(ctx, p.Model.DB(ctx), "LMS Settings")
	if err != nil {
		return nil, err
	}
	if actor.From(ctx).IsGuest() && !s.Bool("allow_guest_access") {
		return []any{}, nil
	}
	rows := SidebarRows(s)
	out := map[string]any{}
	for _, f := range LegacyVisibilityFields {
		out[f] = document.ToInt(s[f])
	}
	webPages := []any{}
	for _, r := range rows {
		n := document.ToString(r["name1"])
		for _, f := range LegacyVisibilityFields {
			if f == n {
				if document.ToInt(r["hidden"]) != 0 {
					out[f] = 0
				} else {
					out[f] = 1
				}
			}
		}
		if r["item_type"] == "Web Page" && document.ToInt(r["hidden"]) == 0 {
			webPages = append(webPages, map[string]any{"web_page": r["web_page"], "route": r["to"], "label": r["label"], "icon": r["icon"], "name": r["name"], "to": r["to"]})
		}
	}
	out["sidebar_rows"] = rows
	out["web_pages"] = webPages
	return out, nil
}

// SidebarRows resolves sidebar rows in idx order.
func SidebarRows(s document.Doc) []map[string]any {
	var rows []map[string]any
	for _, r := range s.Children("sidebar_items") {
		hidden := r.Int("hidden")
		row := map[string]any{
			"name": r.Name(), "name1": nilStr(r.Str("name1")), "item_type": nilStr(r.Str("item_type")),
			"hidden": hidden, "is_standard": r.Int("is_standard"),
			"open_in_new_window": r.Int("open_in_new_window"),
			"web_page":           nil, "icon": nil, "label": nil, "to": nil,
		}
		if hidden == 0 {
			row["web_page"] = nilStr(r.Str("web_page"))
			row["icon"] = nilStr(r.Str("icon"))
			switch r.Str("item_type") {
			case "Web Page", "Route":
				row["to"] = nilStr(r.Str("route"))
			case "External":
				row["to"] = nilStr(r.Str("url"))
			}
		}
		if r.Str("item_type") != "Built-in" {
			row["label"] = nilStr(r.Str("title"))
		}
		rows = append(rows, row)
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	return rows
}

func nilStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
