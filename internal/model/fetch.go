package model

import (
	"context"
	"strings"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
	"lms/internal/store"
)

// applyFetchFrom fills fields declared with fetch_from ("link_field.source_field")
// from the linked document, like Frappe does on save. Children are handled too.
func (m *Model) applyFetchFrom(ctx context.Context, q store.DB, dt *schema.DocType, d document.Doc, old document.Doc) {
	for _, f := range dt.Fields {
		if f.FetchFrom == "" {
			continue
		}
		parts := strings.SplitN(f.FetchFrom, ".", 2)
		if len(parts) != 2 {
			continue
		}
		linkField, src := parts[0], parts[1]
		lf, ok := dt.Field(linkField)
		if !ok || (lf.Fieldtype != "Link" && lf.Fieldtype != "Dynamic Link") {
			continue
		}
		target := lf.Options
		if lf.Fieldtype == "Dynamic Link" {
			target = d.Str(lf.Options)
		}
		linked := d.Str(linkField)
		if linked == "" {
			if _, has := d[linkField]; has {
				d[f.Fieldname] = nil
			}
			continue
		}
		// only refetch when the link changed or the field is empty
		if old != nil && old.Str(linkField) == linked && d.Str(f.Fieldname) != "" {
			continue
		}
		v, err := m.Store.Value(ctx, q, target, linked, src)
		if err != nil {
			continue
		}
		d[f.Fieldname] = v
	}
	for _, tf := range dt.TableFields() {
		cdt, ok := m.Reg.Get(tf.Options)
		if !ok {
			continue
		}
		hasFetch := false
		for _, f := range cdt.Fields {
			if f.FetchFrom != "" {
				hasFetch = true
				break
			}
		}
		if !hasFetch {
			continue
		}
		kids := document.ToDocs(d[tf.Fieldname])
		if kids == nil {
			continue
		}
		for _, k := range kids {
			m.applyFetchFrom(ctx, q, cdt, k, nil)
		}
		d[tf.Fieldname] = kids
	}
}

// validateFields checks Select options (non-empty values must be an option).
func validateFields(dt *schema.DocType, d document.Doc) error {
	for _, f := range dt.Fields {
		if f.Fieldtype != "Select" {
			continue
		}
		v, ok := d[f.Fieldname]
		if !ok || v == nil {
			continue
		}
		s := document.ToString(v)
		if s == "" || f.Options == "" {
			continue
		}
		valid := false
		for _, o := range strings.Split(f.Options, "\n") {
			if strings.TrimSpace(o) == s {
				valid = true
				break
			}
		}
		if !valid {
			return compat.Validation("%s cannot be \"%s\". It should be one of %s", label(f), s, strings.Join(strings.Split(strings.TrimSpace(f.Options), "\n"), ", "))
		}
	}
	return nil
}

func label(f schema.Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Fieldname
}
