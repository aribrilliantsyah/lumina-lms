// Package client implements the generic frappe.client.* CRUD methods.
package client

import (
	"context"
	"strings"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
)

// Client serves frappe.client.*.
type Client struct{ M *model.Model }

// New returns a Client.
func New(m *model.Model) *Client { return &Client{M: m} }

// Register adds the methods.
func (cl *Client) Register(r *compat.Registry) {
	r.Add("frappe.client.get_list", cl.getList)
	r.Add("frappe.client.get_count", cl.getCount)
	r.Add("frappe.client.get", cl.get)
	r.Add("frappe.client.get_value", cl.getValue)
	r.Add("frappe.client.get_single_value", cl.getSingleValue)
	r.Add("frappe.client.insert", cl.insert)
	r.Add("frappe.client.set_value", cl.setValue)
	r.Add("frappe.client.delete", cl.delete)
	r.Add("frappe.client.rename_doc", cl.renameDoc)
}

func cx(c *echo.Context) context.Context { return c.Request().Context() }

// ListQueryFromArgs parses the standard get_list arguments.
func (cl *Client) ListQueryFromArgs(a compat.Args) (store.ListQuery, error) {
	doctype := a.String("doctype")
	dt, err := cl.M.Store.Meta(doctype)
	if err != nil {
		return store.ListQuery{}, err
	}
	lq := store.ListQuery{Doctype: doctype, Parent: a.String("parent")}
	if lq.Fields, err = store.ParseFields(dt, a.Raw("fields")); err != nil {
		return lq, err
	}
	if lq.Filters, err = store.ParseFilters(dt, a.Raw("filters")); err != nil {
		return lq, err
	}
	if lq.OrFilters, err = store.ParseFilters(dt, a.Raw("or_filters")); err != nil {
		return lq, err
	}
	lq.OrderBy = a.String("order_by")
	if _, err := store.ParseOrderBy(dt, lq.OrderBy); err != nil {
		return lq, err
	}
	lq.Start = a.Int("limit_start", a.Int("start", 0))
	lq.Limit = a.Int("limit_page_length", a.Int("limit", 20))
	if lq.Start < 0 || lq.Limit < 0 {
		return lq, compat.Validation("Invalid limit")
	}
	if g := strings.TrimSpace(a.String("group_by")); g != "" {
		if !dt.HasColumn(g) {
			return lq, compat.Validation("Unknown field %s in group_by", g)
		}
		lq.Distinct = true
	}
	return lq, nil
}

func (cl *Client) getList(c *echo.Context, a compat.Args) (any, error) {
	lq, err := cl.ListQueryFromArgs(a)
	if err != nil {
		return nil, err
	}
	rows, err := cl.M.List(cx(c), lq)
	if err != nil {
		return nil, err
	}
	if a.Bool("as_dict") == false && a.Has("as_dict") {
		out := make([][]any, 0, len(rows))
		for _, r := range rows {
			row := make([]any, 0, len(lq.Fields))
			for _, f := range lq.Fields {
				row = append(row, r[f])
			}
			out = append(out, row)
		}
		return out, nil
	}
	return rows, nil
}

func (cl *Client) getCount(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	dt, err := cl.M.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	f, err := store.ParseFilters(dt, a.Raw("filters"))
	if err != nil {
		return nil, err
	}
	return cl.M.Count(cx(c), store.ListQuery{Doctype: doctype, Filters: f})
}

// resolveName returns the name from "name" or "filters".
func (cl *Client) resolveName(ctx context.Context, doctype string, a compat.Args) (string, error) {
	dt, err := cl.M.Store.Meta(doctype)
	if err != nil {
		return "", err
	}
	if dt.IsSingle {
		return doctype, nil
	}
	if n := a.String("name"); n != "" {
		return n, nil
	}
	raw := a.Raw("filters")
	if raw == nil {
		return "", compat.Validation("name or filters required")
	}
	if s, ok := raw.(string); ok && !strings.HasPrefix(strings.TrimSpace(s), "{") && !strings.HasPrefix(strings.TrimSpace(s), "[") {
		return s, nil
	}
	f, err := store.ParseFilters(dt, raw)
	if err != nil {
		return "", err
	}
	rows, err := cl.M.List(ctx, store.ListQuery{Doctype: doctype, Fields: []string{"name"}, Filters: f, Limit: 1})
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", compat.NotFound("%s not found", doctype)
	}
	return rows[0].Name(), nil
}

func (cl *Client) get(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	name, err := cl.resolveName(cx(c), doctype, a)
	if err != nil {
		return nil, err
	}
	d, err := cl.M.Get(cx(c), doctype, name)
	if err != nil {
		return nil, err
	}
	d["doctype"] = doctype
	return d, nil
}

func (cl *Client) getValue(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	dt, err := cl.M.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	raw := a.Raw("fieldname")
	fields, err := store.ParseFields(dt, raw)
	if err != nil {
		return nil, err
	}
	ctx := cx(c)
	if dt.IsSingle {
		d, err := cl.M.Get(ctx, doctype, doctype)
		if err != nil {
			return nil, err
		}
		return d.Pick(fields...), nil
	}
	// permission: read or select at doctype level
	ac := actor.From(ctx)
	if !cl.M.Perm.CanDoctype(ac, doctype, perm.Read) && !cl.M.Perm.CanDoctype(ac, doctype, perm.Select) {
		return nil, compat.Permission("No permission for %s", doctype)
	}
	var filters []store.Filter
	fr := a.Raw("filters")
	if s, ok := fr.(string); ok && !strings.HasPrefix(strings.TrimSpace(s), "{") && !strings.HasPrefix(strings.TrimSpace(s), "[") {
		filters = store.Eq(map[string]any{"name": s})
	} else if filters, err = store.ParseFilters(dt, fr); err != nil {
		return nil, err
	}
	rows, err := cl.M.List(ctx, store.ListQuery{Doctype: doctype, Fields: fields, Filters: filters, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0].Pick(fields...), nil
}

func (cl *Client) getSingleValue(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	dt, err := cl.M.Store.Meta(doctype)
	if err != nil {
		return nil, err
	}
	if !dt.IsSingle {
		return nil, compat.Validation("%s is not a single doctype", doctype)
	}
	field := a.String("field")
	if _, ok := dt.Field(field); !ok {
		return nil, compat.Validation("Unknown field %s", field)
	}
	d, err := cl.M.Get(cx(c), doctype, doctype)
	if err != nil {
		return nil, err
	}
	return d[field], nil
}

func docArg(a compat.Args) (document.Doc, error) {
	var d map[string]any
	if err := a.JSON("doc", &d); err != nil {
		return nil, compat.Validation("Invalid doc")
	}
	if d == nil {
		return nil, compat.Validation("doc is required")
	}
	return document.Doc(d), nil
}

func (cl *Client) insert(c *echo.Context, a compat.Args) (any, error) {
	d, err := docArg(a)
	if err != nil {
		return nil, err
	}
	if d.Doctype() == "" {
		return nil, compat.Validation("doctype is required")
	}
	out, err := cl.M.Insert(cx(c), d)
	if err != nil {
		return nil, err
	}
	out["doctype"] = d.Doctype()
	return out, nil
}

func (cl *Client) setValue(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	name, err := cl.resolveName(cx(c), doctype, a)
	if err != nil {
		return nil, err
	}
	values := document.Doc{}
	if fn := a.Raw("fieldname"); fn != nil {
		if m, ok := fn.(map[string]any); ok {
			for k, v := range m {
				values[k] = v
			}
		} else if s := a.String("fieldname"); strings.HasPrefix(strings.TrimSpace(s), "{") {
			var m map[string]any
			if err := compat.DecodeInto(s, &m); err != nil {
				return nil, compat.Validation("Invalid fieldname")
			}
			for k, v := range m {
				values[k] = v
			}
		} else {
			values[s] = a.Raw("value")
		}
	}
	if len(values) == 0 {
		return nil, compat.Validation("Nothing to update")
	}
	out, err := cl.M.Update(cx(c), doctype, name, values)
	if err != nil {
		return nil, err
	}
	out["doctype"] = doctype
	return out, nil
}

func (cl *Client) delete(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	name, err := cl.resolveName(cx(c), doctype, a)
	if err != nil {
		return nil, err
	}
	return nil, cl.M.Delete(cx(c), doctype, name)
}

func (cl *Client) renameDoc(c *echo.Context, a compat.Args) (any, error) {
	doctype := a.String("doctype")
	oldName := a.String("old_name")
	newName := a.String("new_name")
	if err := cl.M.Rename(cx(c), doctype, oldName, newName); err != nil {
		return nil, err
	}
	return newName, nil
}
