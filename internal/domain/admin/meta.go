package admin

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

var tagRe = regexp.MustCompile(`<[^>]*>`)

func registerMeta(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.get_meta_info", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Website Meta Tag",
			Fields:  []string{"name", "key", "value"},
			Filters: store.Eq(map[string]any{"parent": a.String("type") + "/" + a.String("route")})})
		if err != nil {
			return nil, err
		}
		if rows == nil {
			return []any{}, nil
		}
		return rows, nil
	})
	p.Methods.Add("lms.lms.api.update_meta_info", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		act := common.Actor(c)
		if err := common.OnlyFor(act, common.RoleInstructor, common.RoleEvaluator, common.RoleModerator); err != nil {
			return nil, err
		}
		metaType, okT := a["meta_type"].(string)
		route, okR := a["route"].(string)
		if !okT || !okR {
			return nil, compat.Validation("Meta type and route must be strings.")
		}
		if !canEditMeta(ctx, p, metaType, route, act.User) {
			return nil, compat.Validation("You do not have permission to update meta tags.")
		}
		var raw any
		_ = a.JSON("meta_tags", &raw)
		tags, ok := raw.([]any)
		if !ok {
			return nil, compat.Validation("Meta tags should be a list.")
		}
		return nil, p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
			return saveMetaTags(ctx, p, metaType+"/"+route, tags)
		})
	})
}

func canEditMeta(ctx context.Context, p *platform.Platform, metaType, route, user string) bool {
	q := p.Model.DB(ctx)
	switch metaType {
	case "courses":
		return access.CanModifyCourse(ctx, q, route, user)
	case "batches":
		return access.CanModifyBatch(ctx, q, route, user)
	}
	return false
}

func saveMetaTags(ctx context.Context, p *platform.Platform, parent string, tags []any) error {
	q := p.Model.DB(ctx)
	sudo := model.Sudo(ctx)
	for _, t := range tags {
		tag, ok := t.(map[string]any)
		if !ok {
			continue
		}
		key := document.ToString(tag["key"])
		value := ""
		if compat.Truthy(tag["value"]) || document.ToString(tag["value"]) != "" {
			value = strings.TrimSpace(tagRe.ReplaceAllString(document.ToString(tag["value"]), ""))
		}
		var existing string
		_ = q.QueryRow(ctx, `SELECT name FROM website_meta_tag WHERE parent = $1 AND parenttype = 'Website Route Meta'
			AND parentfield = 'meta_tags' AND key = $2 LIMIT 1`, parent, key).Scan(&existing)
		switch {
		case existing != "" && value == "":
			if _, err := q.Exec(ctx, `DELETE FROM website_meta_tag WHERE name = $1`, existing); err != nil {
				return err
			}
		case existing != "":
			if err := p.Store.SetValue(ctx, q, "Website Meta Tag", existing, document.Doc{"value": value}); err != nil {
				return err
			}
		case value != "":
			row := document.Doc{"key": key, "value": value}
			if ok, _ := p.Store.Exists(ctx, q, "Website Route Meta", parent); !ok {
				if _, err := p.Model.Insert(sudo, document.Doc{"doctype": "Website Route Meta", "name": parent,
					"meta_tags": []document.Doc{row}}); err != nil {
					return err
				}
				continue
			}
			row["doctype"] = "Website Meta Tag"
			row["parent"], row["parenttype"], row["parentfield"] = parent, "Website Route Meta", "meta_tags"
			if _, err := p.Model.Insert(sudo, row); err != nil {
				return err
			}
		}
	}
	return nil
}

// dbDelete ports frappe.db.delete(doctype, filters): raw delete, no hooks.
// Doctypes this build does not define are skipped.
func dbDelete(ctx context.Context, p *platform.Platform, doctype string, filters map[string]any) error {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil
	}
	var where []string
	var args []any
	for k, v := range filters {
		if !dt.HasColumn(k) {
			return fmt.Errorf("dbDelete: unknown column %s.%s", doctype, k)
		}
		args = append(args, v)
		where = append(where, fmt.Sprintf("%s = $%d", store.QI(k), len(args)))
	}
	_, err := p.Model.DB(ctx).Exec(ctx, "DELETE FROM "+store.QI(dt.Table())+" WHERE "+strings.Join(where, " AND "), args...)
	return err
}

// dbClear ports frappe.db.set_value(doctype, {match: value}, {fields: None}).
func dbClear(ctx context.Context, p *platform.Platform, doctype, match, value string, fields ...string) error {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil
	}
	var sets []string
	for _, f := range fields {
		if dt.HasColumn(f) {
			sets = append(sets, store.QI(f)+" = NULL")
		}
	}
	if len(sets) == 0 || !dt.HasColumn(match) {
		return nil
	}
	_, err := p.Model.DB(ctx).Exec(ctx, "UPDATE "+store.QI(dt.Table())+" SET "+strings.Join(sets, ", ")+" WHERE "+store.QI(match)+" = $1", value)
	return err
}

func pluck(ctx context.Context, p *platform.Platform, doctype, field string, filters map[string]any) ([]string, error) {
	if _, ok := p.Reg.Get(doctype); !ok {
		return nil, nil
	}
	return p.Store.Pluck(ctx, p.Model.DB(ctx), doctype, field, store.Eq(filters))
}
