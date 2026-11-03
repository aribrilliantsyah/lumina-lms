// Package install seeds a fresh database (port of lms/install.py + fixtures).
package install

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/store"
)

//go:embed fixtures/*.json
var fixtures embed.FS

// LMSRoles are created on install.
var LMSRoles = []string{"Course Creator", "Moderator", "Batch Evaluator", "LMS Student"}

// SystemRoles exist for permission rules.
var SystemRoles = []string{"System Manager", "Administrator", "Guest", "All", "Website Manager"}

// StandardSidebar are the built-in sidebar rows.
var StandardSidebar = []string{"home", "search", "notifications", "courses", "programs", "batches",
	"certifications", "jobs", "statistics", "contact_us", "quizzes", "assignments", "programming_exercises", "certificates"}

// Run makes the database usable: roles, Administrator, settings defaults, fixtures.
// It is idempotent.
func Run(ctx context.Context, m *model.Model, adminPassword string) error {
	ctx = model.Sudo(actor.With(ctx, actor.System))
	q := m.DB(ctx)
	for _, r := range append(append([]string{}, SystemRoles...), LMSRoles...) {
		if !m.Exists(ctx, "Role", r) {
			if _, err := m.Insert(ctx, document.Doc{"doctype": "Role", "role_name": r, "name": r, "desk_access": 1}); err != nil {
				return fmt.Errorf("role %s: %w", r, err)
			}
		}
	}
	if !m.Exists(ctx, "User", "Administrator") {
		roles := []any{}
		for _, r := range append([]string{"System Manager"}, LMSRoles...) {
			roles = append(roles, map[string]any{"role": r})
		}
		if _, err := m.Insert(ctx, document.Doc{"doctype": "User", "name": "Administrator", "email": "admin@example.com",
			"first_name": "Administrator", "full_name": "Administrator", "enabled": 1, "user_type": "System User", "roles": roles}); err != nil {
			return fmt.Errorf("administrator: %w", err)
		}
	}
	if !m.Exists(ctx, "User", "Guest") {
		if _, err := m.Insert(ctx, document.Doc{"doctype": "User", "name": "Guest", "email": "guest@example.com",
			"first_name": "Guest", "full_name": "Guest", "enabled": 1, "user_type": "Website User"}); err != nil {
			return fmt.Errorf("guest: %w", err)
		}
	}
	if adminPassword != "" {
		if err := auth.SetPassword(ctx, q, "Administrator", adminPassword); err != nil {
			return err
		}
	}
	// Seed default sidebar rows if missing.
	ls, err := m.Store.GetSingle(ctx, q, "LMS Settings")
	if err != nil {
		return err
	}
	existing := ls.Children("sidebar_items")
	have := map[string]bool{}
	for _, r := range existing {
		have[r.Str("name1")] = true
	}
	// Seed every built-in row on a fresh site; on an existing one append only
	// built-ins added since (e.g. Certificates), keeping the admin's rows.
	if len(existing) == 0 || len(have) > 0 && !allPresent(have) {
		var rows []any
		for _, r := range existing {
			rows = append(rows, map[string]any(r))
		}
		for _, n := range StandardSidebar {
			if !have[n] {
				rows = append(rows, map[string]any{"name1": n, "is_standard": 1, "item_type": "Built-in", "hidden": 0})
			}
		}
		if _, err := m.Store.Update(ctx, q, actor.System, "LMS Settings", "LMS Settings", document.Doc{"sidebar_items": rows}); err != nil {
			return fmt.Errorf("sidebar: %w", err)
		}
	}
	if err := loadFixtures(ctx, m); err != nil {
		return err
	}
	ls, err = m.Store.GetSingle(ctx, q, "LMS Settings")
	if err != nil {
		return err
	}
	if ls.Str("default_currency") == "" {
		if _, err := m.Store.Update(ctx, q, actor.System, "LMS Settings", "LMS Settings", document.Doc{"default_currency": "IDR"}); err != nil {
			return fmt.Errorf("default_currency: %w", err)
		}
	}
	if err := markExistingSitesSetUp(ctx, m); err != nil {
		return err
	}
	// "Learning" was the upstream default name; an install that never chose
	// its own name follows the product rename to Lumina.
	ws, _ := m.Store.GetSingle(ctx, q, "Website Settings")
	if n := ws.Str("app_name"); n == "" || n == "Learning" || n == "Frappe Learning" {
		if _, err := m.Store.Update(ctx, q, actor.System, "Website Settings", "Website Settings", document.Doc{"app_name": DefaultAppName}); err != nil {
			return err
		}
	}
	return nil
}

// SetupComplete reports whether the first-run wizard has been finished.
func SetupComplete(ctx context.Context, m *model.Model) bool {
	v, err := m.Store.SingleValue(ctx, m.DB(ctx), "System Settings", "setup_complete")
	return err == nil && document.ToInt(v) == 1
}

// MarkSetupComplete closes the first-run wizard (used by tests and upgrades).
func MarkSetupComplete(ctx context.Context, m *model.Model) error {
	_, err := m.Store.Update(ctx, m.DB(ctx), actor.System, "System Settings", "System Settings", document.Doc{"setup_complete": 1})
	return err
}

// markExistingSitesSetUp: a database that already has real users predates the
// wizard, so it must not be sent back through it.
func markExistingSitesSetUp(ctx context.Context, m *model.Model) error {
	if SetupComplete(ctx, m) {
		return nil
	}
	var n int64
	_ = m.DB(ctx).QueryRow(ctx, `SELECT count(*) FROM "user" WHERE name NOT IN ('Administrator', 'Guest')`).Scan(&n)
	if n == 0 {
		return nil
	}
	return MarkSetupComplete(ctx, m)
}

// DefaultAppName is the product name shown until a site sets its own.
const DefaultAppName = "Lumina"

func loadFixtures(ctx context.Context, m *model.Model) error {
	entries, err := fixtures.ReadDir("fixtures")
	if err != nil {
		return err
	}
	for _, e := range entries {
		b, err := fixtures.ReadFile("fixtures/" + e.Name())
		if err != nil {
			return err
		}
		var docs []map[string]any
		if err := json.Unmarshal(b, &docs); err != nil {
			return fmt.Errorf("%s: %w", e.Name(), err)
		}
		for _, d := range docs {
			doc := document.Doc(d)
			dt, ok := m.Reg.Get(doc.Doctype())
			if !ok {
				continue
			}
			if doc.Name() != "" && m.Exists(ctx, dt.Name, doc.Name()) {
				continue
			}
			clean := document.Doc{}
			for k, v := range doc {
				if k == "doctype" || k == "name" || dt.HasColumn(k) {
					clean[k] = v
				} else if f, ok := dt.Field(k); ok && f.Fieldtype == "Table" {
					clean[k] = v
				}
			}
			for _, k := range []string{"modified", "creation", "owner", "modified_by"} {
				delete(clean, k)
			}
			if _, err := m.Insert(ctx, clean); err != nil {
				if store.IgnoredKey("") {
					continue
				}
				return fmt.Errorf("fixture %s %s: %w", dt.Name, doc.Name(), err)
			}
		}
	}
	return nil
}

func allPresent(have map[string]bool) bool {
	for _, n := range StandardSidebar {
		if !have[n] {
			return false
		}
	}
	return true
}
