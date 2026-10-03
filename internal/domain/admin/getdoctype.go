package admin

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
)

// Port of frappe.desk.form.load.getdoctype and frappe.meta.get_field_currency.
//
// The meta is served from the doctype JSON as written (every DocField key the
// file carries — depends_on, description, in_list_view, ... — rides along),
// normalised the way Frappe's Meta.as_dict() emits it.

var (
	rawDoctypesOnce sync.Once
	rawDoctypes     map[string]map[string]any
)

func loadRawDoctypes() map[string]map[string]any {
	rawDoctypesOnce.Do(func() {
		rawDoctypes = map[string]map[string]any{}
		_ = fs.WalkDir(schema.Embedded, "doctypes", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
				return nil
			}
			b, err := fs.ReadFile(schema.Embedded, path)
			if err != nil {
				return nil
			}
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				if n, _ := m["name"].(string); n != "" {
					rawDoctypes[n] = m
				}
			}
			return nil
		})
	})
	return rawDoctypes
}

// docFieldDefaults are the DocField keys Frappe always sends (0/None when unset).
var docFieldDefaults = map[string]any{
	"reqd": 0, "hidden": 0, "read_only": 0, "unique": 0, "in_list_view": 0, "in_standard_filter": 0,
	"permlevel": 0, "bold": 0, "collapsible": 0, "allow_on_submit": 0, "no_copy": 0, "print_hide": 0,
	"set_only_once": 0, "search_index": 0, "ignore_user_permissions": 0, "non_negative": 0,
	"label": nil, "options": nil, "default": nil, "depends_on": nil, "mandatory_depends_on": nil,
	"read_only_depends_on": nil, "description": nil, "fetch_from": nil, "precision": "",
}

var docTypeDefaults = map[string]any{
	"istable": 0, "issingle": 0, "is_submittable": 0, "editable_grid": 0, "allow_rename": 0,
	"track_changes": 0, "title_field": nil, "search_fields": nil, "sort_field": "creation", "sort_order": "DESC",
	"autoname": nil, "show_title_field_in_link": 0, "allow_import": 0, "quick_entry": 0,
}

// metaDict builds the Meta.as_dict() of one doctype (nil when unknown).
func metaDict(p *platform.Platform, doctype string) map[string]any {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil
	}
	raw := loadRawDoctypes()[doctype]
	out := map[string]any{}
	for k, v := range docTypeDefaults {
		out[k] = v
	}
	for k, v := range raw {
		if k != "fields" && k != "permissions" {
			out[k] = v
		}
	}
	out["doctype"] = "DocType"
	out["name"] = dt.Name
	out["module"] = dt.Module

	rawFields := map[string]map[string]any{}
	if list, ok := raw["fields"].([]any); ok {
		for _, f := range list {
			if m, ok := f.(map[string]any); ok {
				if n, _ := m["fieldname"].(string); n != "" {
					rawFields[n] = m
				}
			}
		}
	}
	fields := make([]map[string]any, 0, len(dt.Fields))
	for i, f := range dt.Fields {
		row := map[string]any{}
		for k, v := range docFieldDefaults {
			row[k] = v
		}
		for k, v := range rawFields[f.Fieldname] {
			row[k] = v
		}
		row["fieldname"], row["fieldtype"] = f.Fieldname, f.Fieldtype
		row["name"] = dt.Name + "-" + f.Fieldname
		row["doctype"], row["parent"], row["parenttype"], row["parentfield"] = "DocField", dt.Name, "DocType", "fields"
		row["idx"] = i + 1
		fields = append(fields, row)
	}
	out["fields"] = fields

	perms := make([]map[string]any, 0, len(dt.Permissions))
	for i, pr := range dt.Permissions {
		row := map[string]any{"doctype": "DocPerm", "parent": dt.Name, "parenttype": "DocType", "parentfield": "permissions",
			"idx": i + 1, "role": pr.Role, "permlevel": pr.Permlevel, "if_owner": b2i(bool(pr.IfOwner))}
		for _, pt := range []string{"read", "write", "create", "delete", "submit", "cancel", "amend", "share",
			"report", "export", "import", "print", "email", "select"} {
			row[pt] = b2i(pr.Has(pt))
		}
		perms = append(perms, row)
	}
	out["permissions"] = perms
	out["__js"], out["__css"], out["__list_js"] = "", "", ""
	out["__messages"] = map[string]any{}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// metaBundle ports get_meta_bundle: the doctype plus the metas of its tables.
func metaBundle(p *platform.Platform, doctype string) []map[string]any {
	m := metaDict(p, doctype)
	if m == nil {
		return nil
	}
	bundle := []map[string]any{m}
	dt, _ := p.Reg.Get(doctype)
	for _, tf := range dt.TableFields() {
		if cm := metaDict(p, tf.Options); cm != nil {
			bundle = append(bundle, cm)
		}
	}
	return bundle
}

// parentDoctype ports frappe.model.meta.get_parent_dt.
func parentDoctype(p *platform.Platform, child string) string {
	dt, ok := p.Reg.Get(child)
	if !ok || !bool(dt.IsTable) {
		return ""
	}
	for _, d := range p.Reg.All() {
		for _, tf := range d.TableFields() {
			if tf.Options == child {
				return d.Name
			}
		}
	}
	return ""
}

func registerMetaMethods(p *platform.Platform) {
	p.Methods.Register(compat.Method{Name: "frappe.desk.form.load.getdoctype", Raw: true,
		Handler: func(c *echo.Context, a compat.Args) (any, error) {
			doctype := a.String("doctype")
			if _, ok := p.Reg.Get(doctype); !ok {
				return nil, compat.NotFound("DocType %s not found", doctype)
			}
			resp := map[string]any{}
			var docs []map[string]any
			parent := ""
			if a.Bool("with_parent") {
				if parent = parentDoctype(p, doctype); parent != "" {
					docs = metaBundle(p, parent)
					resp["parent_dt"] = parent
				}
			}
			if docs == nil {
				docs = metaBundle(p, doctype)
			}
			resp["user_settings"] = "{}"
			if ts := a.String("cached_timestamp"); ts != "" && ts == document.ToString(docs[0]["modified"]) {
				resp["message"] = "use_cache"
				return nil, c.JSON(http.StatusOK, resp)
			}
			resp["docs"] = compat.Normalize(docs)
			return nil, c.JSON(http.StatusOK, resp)
		}})
	p.Methods.Add("frappe.meta.get_field_currency", func(c *echo.Context, a compat.Args) (any, error) {
		var df, doc map[string]any
		_ = a.JSON("df", &df)
		_ = a.JSON("doc", &doc)
		return fieldCurrency(c, p, df, document.Doc(doc))
	})
}

// fieldCurrency ports frappe.model.meta.get_field_currency (without the
// request-local memo). Cross-record reads are permission checked.
func fieldCurrency(c *echo.Context, p *platform.Platform, df map[string]any, doc document.Doc) (any, error) {
	options := document.ToString(df["options"])
	if options == "" || doc == nil {
		return nil, nil
	}
	ctx := common.Ctx(c)
	act := common.Actor(c)
	read := func(doctype, name, field string) (any, error) {
		dt, ok := p.Reg.Get(doctype)
		if !ok || !dt.HasColumn(field) || name == "" {
			return nil, nil
		}
		d, err := p.Store.Get(ctx, p.Model.DB(ctx), doctype, name)
		if err != nil {
			if compat.IsExc(err, "DoesNotExistError") {
				return nil, nil
			}
			return nil, err
		}
		if !p.Perm.Can(ctx, act, doctype, perm.Read, d) {
			return nil, compat.Permission("No permission for %s", doctype)
		}
		return d[field], nil
	}
	if strings.Contains(options, ":") {
		parts := strings.Split(options, ":")
		if len(parts) == 3 && doc.Str(parts[1]) != "" {
			return nilIfBlank(read(parts[0], doc.Str(parts[1]), parts[2]))
		}
		return nil, nil
	}
	if cur := doc.Str(options); cur != "" {
		return cur, nil
	}
	if pt := doc.Str("parenttype"); pt != "" {
		if pdt, ok := p.Reg.Get(pt); ok {
			if _, has := pdt.Field(options); has {
				return nilIfBlank(read(pt, doc.Str("parent"), options))
			}
		}
	}
	return nil, nil
}

func nilIfBlank(v any, err error) (any, error) {
	if err != nil || document.ToString(v) == "" {
		return nil, err
	}
	return v, nil
}

