package admin

import (
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"sort"
	"strings"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/shell"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/store"
)

// lockedVisible are sidebar rows that may never be hidden (sidebar.LOCKED_VISIBLE).
var lockedVisible = []string{"home"}

// sidebarRowFields are the only fields copied when the sidebar table is rebuilt.
var sidebarRowFields = []string{"name1", "is_standard", "item_type", "hidden", "web_page", "route", "title", "url", "open_in_new_window", "icon"}

func bold(s string) string { return "<strong>" + s + "</strong>" }

// registerSettingsHooks ports LMSSettings.validate.
func registerSettingsHooks(p *platform.Platform) {
	p.Hooks.On("LMS Settings", hooks.Validate, func(hc *hooks.Ctx) error {
		d := hc.Doc
		if err := validateGoogleSettings(p, hc); err != nil {
			return err
		}
		if err := validateSignup(p, hc); err != nil {
			return err
		}
		if err := validateContactUs(d); err != nil {
			return err
		}
		if d.Int("lesson_dwell_time") < 1 {
			return compat.Validation("Lesson Dwell Time must be at least 1 second.")
		}
		return validateSidebarItems(hc)
	})
}

func validateGoogleSettings(p *platform.Platform, hc *hooks.Ctx) error {
	if !hc.Doc.Bool("send_calendar_invite_for_evaluations") {
		return nil
	}
	var gs document.Doc
	if _, ok := p.Reg.Get("Google Settings"); ok {
		gs, _ = p.Store.GetSingle(hc.Ctx, hc.Tx, "Google Settings")
	}
	if !gs.Bool("enable") {
		return compat.Validation("Enable Google API in Google Settings to send calendar invites for evaluations.")
	}
	if gs.Str("client_id") == "" || gs.Str("client_secret") == "" {
		return compat.Validation("Enter Client Id and Client Secret in Google Settings to send calendar invites for evaluations.")
	}
	var calendars int64
	if _, ok := p.Reg.Get("Google Calendar"); ok {
		calendars, _ = p.Store.Count(hc.Ctx, hc.Tx, store.ListQuery{Doctype: "Google Calendar"})
	}
	if calendars == 0 {
		return compat.Validation("Please add <a href='/app/google-calendar'>%s</a> for <a href='/app/course-evaluator'>%s</a> to send calendar invites for evaluations.",
			bold("Google Calendar"), bold("Course Evaluator"))
	}
	return nil
}

func validateSignup(p *platform.Platform, hc *hooks.Ctx) error {
	if hc.Old != nil && hc.Old.Int("disable_signup") == hc.Doc.Int("disable_signup") {
		return nil
	}
	return p.Store.SetValue(hc.Ctx, hc.Tx, "Website Settings", "Website Settings",
		document.Doc{"disable_signup": hc.Doc.Int("disable_signup")})
}

func validateContactUs(d document.Doc) error {
	if e := d.Str("contact_us_email"); e != "" && !validEmail(e) {
		return compat.Validation("Please enter a valid Contact Us Email.")
	}
	if u := d.Str("contact_us_url"); u != "" && !validURL(u) {
		// validate_url(..., throw=True) raises its own message first.
		return compat.Validation("'%s' is not a valid URL", bold(u))
	}
	return nil
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == strings.TrimSpace(s) && strings.Contains(a.Address, ".")
}

// validURL ports frappe.utils.validate_url(txt, valid_schemes=["http","https"]).
func validURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// scrub ports frappe.scrub.
func scrub(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(s, " ", "_"), "-", "_"))
}

func uniqueName(base string, taken map[string]bool) string {
	if base == "" {
		base = "item"
	}
	base = scrub(base)
	if base == "" {
		base = "item"
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s_%d", base, i)
		if !taken[n] {
			return n
		}
	}
}

// validateSidebarItems ports sidebar.validate_sidebar_items.
func validateSidebarItems(hc *hooks.Ctx) error {
	rows := hc.Doc.Children("sidebar_items")
	for i, r := range rows {
		r["idx"] = i + 1
	}
	taken := map[string]bool{}
	for _, r := range rows {
		if n := r.Str("name1"); n != "" {
			taken[n] = true
		}
	}
	for _, r := range rows {
		if r.Str("name1") != "" {
			continue
		}
		base := r.Str("web_page")
		if base == "" {
			base = r.Str("title")
		}
		if base == "" {
			base = r.Str("item_type")
		}
		r["name1"] = uniqueName(base, taken)
		taken[r.Str("name1")] = true
	}
	hc.Doc["sidebar_items"] = rows
	if err := refuseStandardDeletion(hc.Old, rows); err != nil {
		return err
	}
	return validateSidebarTargets(rows)
}

func refuseStandardDeletion(old document.Doc, rows []document.Doc) error {
	if old == nil {
		return nil
	}
	now := map[string]bool{}
	for _, r := range rows {
		if r.Bool("is_standard") {
			now[r.Str("name1")] = true
		}
	}
	var deleted []string
	for _, r := range old.Children("sidebar_items") {
		n := r.Str("name1")
		if r.Bool("is_standard") && !now[n] && slices.Contains(shell.StandardSidebarItems, n) && !slices.Contains(deleted, n) {
			deleted = append(deleted, n)
		}
	}
	if len(deleted) == 0 {
		return nil
	}
	sort.Strings(deleted)
	return compat.Validation("Cannot delete the built-in sidebar links %s. Switch them off instead.", bold(strings.Join(deleted, ", ")))
}

func validateSidebarTargets(rows []document.Doc) error {
	seen := map[string]bool{}
	for _, r := range rows {
		idx, n, typ := r.Int("idx"), r.Str("name1"), r.Str("item_type")
		if seen[n] {
			return compat.Validation("Sidebar row %d: the id %s is already used by another row. Give this one another name.", idx, bold(n))
		}
		seen[n] = true
		if slices.Contains(lockedVisible, n) && r.Bool("hidden") {
			return compat.Validation("Sidebar row %d: Home cannot be switched off. It is the page the app opens on.", idx)
		}
		if typ != "" && typ != "Built-in" && r.Str("icon") == "" {
			return compat.Validation("Sidebar row %d: choose an icon for this link.", idx)
		}
		switch typ {
		case "Built-in":
			if !slices.Contains(shell.StandardSidebarItems, n) {
				return compat.Validation("Sidebar row %d: %s is not a built-in link. Choose another type for it.", idx, bold(n))
			}
		case "Web Page":
			if r.Str("web_page") == "" {
				return compat.Validation("Sidebar row %d: choose the web page this link opens.", idx)
			}
		case "Route":
			route := r.Str("route")
			if route == "" {
				return compat.Validation("Sidebar row %d: enter the path this link opens, for example /handbook.", idx)
			}
			if !strings.HasPrefix(route, "/") || (len(route) > 1 && (route[1] == '/' || route[1] == '\\')) {
				return compat.Validation("Sidebar row %d: the path must begin with a single / and stay on this site. Use an External link to leave it.", idx)
			}
		case "External":
			if r.Str("url") == "" {
				return compat.Validation("Sidebar row %d: enter the address this link opens.", idx)
			}
			if !validURL(r.Str("url")) {
				return compat.Validation("Sidebar row %d: the address must begin with http:// or https://.", idx)
			}
		}
	}
	return nil
}
