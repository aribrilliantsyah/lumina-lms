package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/store"
)

func registerIntegrations(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.get_unsplash_photos", func(c *echo.Context, a compat.Args) (any, error) {
		kw := a.Raw("keyword")
		if kw != nil {
			if _, ok := kw.(string); !ok {
				return nil, compat.Validation("Keyword must be a string.")
			}
		}
		return unsplashPhotos(c.Request().Context(), p, a.String("keyword"))
	})
	// raven and raven_integration are not part of this backend, so the install
	// half of the answer is always "not installed".
	p.Methods.Add("lms.raven_provider.get_raven_setup", func(c *echo.Context, a compat.Args) (any, error) {
		if err := common.OnlyFor(common.Actor(c), common.RoleSystemManager); err != nil {
			return nil, err
		}
		return map[string]any{"raven": false, "raven_integration": false, "enabled": false}, nil
	})
	p.Methods.Add("lms.lms.api.get_payment_gateway_details", func(c *echo.Context, a compat.Args) (any, error) {
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		return paymentGatewayDetails(c.Request().Context(), p, a.String("payment_gateway"))
	})
	p.Methods.Add("lms.lms.api.get_new_gateway_fields", func(c *echo.Context, a compat.Args) (any, error) {
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		doctype := a.String("doctype")
		fields, ok := rawFields(doctype)
		if !ok {
			return nil, compat.Validation("%s not found", doctype)
		}
		return transformedFields(context.Background(), p, fields, nil), nil
	})
}

// unsplashBaseURL is a var so tests can point it at a stub server.
var unsplashBaseURL = "https://api.unsplash.com"

var unsplashCache struct {
	sync.Mutex
	photos any
}

// unsplashPhotos ports api.get_unsplash_photos and lms/unsplash.py. An
// unconfigured site answers an empty list, and only a non-empty list is cached.
func unsplashPhotos(ctx context.Context, p *platform.Platform, keyword string) (any, error) {
	if keyword != "" {
		data, err := unsplashRequest(ctx, p, "/search/photos?query="+url.QueryEscape(keyword))
		if err != nil {
			return nil, err
		}
		if m, ok := data.(map[string]any); ok {
			if r, ok := m["results"].([]any); ok && len(r) > 0 {
				return r, nil
			}
		}
		return []any{}, nil
	}
	unsplashCache.Lock()
	defer unsplashCache.Unlock()
	if unsplashCache.photos != nil {
		return unsplashCache.photos, nil
	}
	data, err := unsplashRequest(ctx, p, "/photos")
	if err != nil {
		return nil, err
	}
	list, ok := data.([]any)
	if !ok || len(list) == 0 {
		return []any{}, nil
	}
	unsplashCache.photos = list
	return list, nil
}

func unsplashRequest(ctx context.Context, p *platform.Platform, path string) (any, error) {
	key := document.ToString(setting(ctx, p, "unsplash_access_key"))
	if key == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, unsplashBaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Version", "v1")
	req.Header.Set("Authorization", "Client-ID "+key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("unsplash: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("unsplash: HTTP %d", resp.StatusCode)
	}
	var out any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("unsplash: %w", err)
	}
	return out, nil
}

// paymentGatewayDetails ports api.get_payment_gateway_details.
func paymentGatewayDetails(ctx context.Context, p *platform.Platform, gateway string) (any, error) {
	gw, err := p.Store.Get(ctx, db(ctx, p), "Payment Gateway", gateway)
	if err != nil {
		return nil, err
	}
	doctype, docname := gateway+" Settings", gateway+" Settings"
	if gw.Str("gateway_controller") != "" {
		doctype, docname = gw.Str("gateway_settings"), gw.Str("gateway_controller")
	}
	fields, ok := rawFields(doctype)
	dt, known := p.Reg.Get(doctype)
	if !ok || !known {
		return nil, compat.Validation("%s Settings not found", gateway)
	}
	var data document.Doc
	if dt.IsSingle {
		data, err = p.Store.GetSingle(ctx, db(ctx, p), doctype)
	} else {
		data, err = p.Store.Get(ctx, db(ctx, p), doctype, docname)
	}
	if err != nil {
		return nil, compat.Validation("%s Settings not found", gateway)
	}
	// Frappe keeps secrets out of the column and shows a mask of their length.
	for _, f := range fields {
		if f.Fieldtype == "Password" {
			if s := data.Str(f.Fieldname); s != "" {
				data[f.Fieldname] = strings.Repeat("*", len(s))
			}
		}
	}
	return map[string]any{
		"fields":  transformedFields(ctx, p, fields, data),
		"data":    data,
		"doctype": doctype,
		"docname": docname,
	}, nil
}

// transformedFields ports api.get_transformed_fields.
func transformedFields(ctx context.Context, p *platform.Platform, fields []rawField, data document.Doc) []map[string]any {
	out := []map[string]any{}
	for _, f := range fields {
		if f.Fieldtype == "Column Break" || f.Fieldtype == "Section Break" {
			continue
		}
		ft := f.Fieldtype
		switch ft {
		case "Attach", "Attach Image":
			ft = "Upload"
			if data != nil && data.Str(f.Fieldname) != "" {
				data[f.Fieldname] = fileInfo(ctx, p, data.Str(f.Fieldname))
			}
		case "Check":
			ft = "checkbox"
		}
		field := map[string]any{"label": f.Label, "name": f.Fieldname, "type": ft}
		if f.reqd() == 1 {
			field["reqd"] = 1
		}
		if f.Options != "" {
			field["options"] = f.Options
		}
		if d := f.defaultValue(); d != nil {
			field["default"] = d
		}
		if f.Description != "" {
			field["description"] = f.Description
		}
		out = append(out, field)
	}
	return out
}

func fileInfo(ctx context.Context, p *platform.Platform, fileURL string) any {
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "File",
		Fields: []string{"file_name", "file_size", "file_url"}, Filters: store.Eq(map[string]any{"file_url": fileURL}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rows[0]
}
