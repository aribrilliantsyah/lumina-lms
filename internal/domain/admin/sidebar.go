package admin

import (
	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/domain/shell"
	"lms/internal/platform"
	"lms/internal/store"
)

func registerSidebar(p *platform.Platform) {
	r := p.Methods
	r.Add("lms.lms.api.update_sidebar_item", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		webpage := a.String("webpage")
		n, err := p.Store.Count(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Web Page",
			Filters: store.Eq(map[string]any{"name": webpage, "published": 1})})
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, compat.Validation("%s is not a published web page.", bold(webpage))
		}
		s, err := p.Store.GetSingle(ctx, p.Model.DB(ctx), "LMS Settings")
		if err != nil {
			return nil, err
		}
		icon := nilIfEmpty(a.String("icon"))
		rows := s.Children("sidebar_items")
		found := false
		for _, row := range rows {
			if row.Str("item_type") == "Web Page" && row.Str("web_page") == webpage {
				row["icon"] = icon
				found = true
				break
			}
		}
		if !found {
			rows = append(rows, document.Doc{"item_type": "Web Page", "web_page": webpage, "icon": icon})
		}
		if _, err := p.Model.Update(ctx, "LMS Settings", "LMS Settings", document.Doc{"sidebar_items": rows}); err != nil {
			return nil, err
		}
		return shell.SidebarSettings(ctx, p)
	})
	r.Add("lms.lms.api.save_sidebar_items", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		var raw any
		if err := a.JSON("rows", &raw); err != nil {
			return nil, compat.Validation("Sidebar rows must be a list.")
		}
		list, ok := raw.([]any)
		if !ok {
			return nil, compat.Validation("Sidebar rows must be a list.")
		}
		rows := make([]document.Doc, 0, len(list))
		for i, e := range list {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, compat.Validation("Each sidebar row must be an object.")
			}
			item := document.Doc{"idx": i + 1}
			for _, f := range sidebarRowFields {
				item[f] = m[f]
			}
			rows = append(rows, item)
		}
		if _, err := p.Model.Update(ctx, "LMS Settings", "LMS Settings", document.Doc{"sidebar_items": rows}); err != nil {
			return nil, err
		}
		return shell.SidebarSettings(ctx, p)
	})
	r.Add("lms.lms.api.delete_sidebar_item", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		_, err := p.Model.DB(ctx).Exec(ctx, `DELETE FROM lms_sidebar_item WHERE web_page = $1
			AND parenttype = 'LMS Settings' AND parentfield = 'sidebar_items' AND parent = 'LMS Settings'`, a.String("webpage"))
		return nil, err
	})
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
