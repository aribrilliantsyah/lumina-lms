package store

import (
	"context"
	"fmt"
	"strings"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

// Get loads a document with its child tables.
func (s *Store) Get(ctx context.Context, q DB, doctype, name string) (document.Doc, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return nil, err
	}
	if dt.IsSingle {
		return s.GetSingle(ctx, q, doctype)
	}
	sql := fmt.Sprintf("SELECT %s FROM %s WHERE name = $1", strings.Join(selectCols(dt), ", "), qi(dt.Table()))
	rows, err := q.Query(ctx, sql, name)
	if err != nil {
		return nil, err
	}
	docs, err := scanRows(rows, dt)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, compat.NotFound("%s %s not found", doctype, name)
	}
	d := docs[0]
	d["doctype"] = doctype
	if err := s.loadChildren(ctx, q, dt, d); err != nil {
		return nil, err
	}
	return d, nil
}

// Exists reports whether a document exists.
func (s *Store) Exists(ctx context.Context, q DB, doctype, name string) (bool, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return false, err
	}
	var one int
	err = q.QueryRow(ctx, fmt.Sprintf("SELECT 1 FROM %s WHERE name = $1", qi(dt.Table())), name).Scan(&one)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *Store) loadChildren(ctx context.Context, q DB, dt *schema.DocType, d document.Doc) error {
	for _, f := range dt.TableFields() {
		cdt, ok := s.Reg.Get(f.Options)
		if !ok {
			d[f.Fieldname] = []document.Doc{}
			continue
		}
		sql := fmt.Sprintf("SELECT %s FROM %s WHERE parent = $1 AND parenttype = $2 AND parentfield = $3 ORDER BY idx",
			strings.Join(selectCols(cdt), ", "), qi(cdt.Table()))
		rows, err := q.Query(ctx, sql, d.Name(), dt.Name, f.Fieldname)
		if err != nil {
			return err
		}
		kids, err := scanRows(rows, cdt)
		if err != nil {
			return err
		}
		for _, k := range kids {
			k["doctype"] = cdt.Name
		}
		if kids == nil {
			kids = []document.Doc{}
		}
		d[f.Fieldname] = kids
	}
	return nil
}

// GetSingle loads a single doctype from the singles table.
func (s *Store) GetSingle(ctx context.Context, q DB, doctype string) (document.Doc, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT field, value FROM singles WHERE doctype = $1", doctype)
	if err != nil {
		return nil, err
	}
	stored := map[string]*string{}
	for rows.Next() {
		var f string
		var v *string
		if err := rows.Scan(&f, &v); err != nil {
			rows.Close()
			return nil, err
		}
		stored[f] = v
	}
	rows.Close()
	d := document.Doc{"doctype": doctype, "name": doctype}
	for _, f := range dt.DataFields() {
		raw, ok := stored[f.Fieldname]
		var str *string
		if ok {
			str = raw
		} else if def := f.DefaultString(); def != "" {
			str = &def
		}
		d[f.Fieldname] = castSingle(f.Fieldtype, str)
	}
	if v, ok := stored["modified"]; ok && v != nil {
		d["modified"] = *v
	}
	if err := s.loadChildren(ctx, q, dt, d); err != nil {
		return nil, err
	}
	return d, nil
}

func castSingle(ft string, v *string) any {
	if v == nil {
		if ft == "Check" {
			return int64(0)
		}
		return nil
	}
	switch ft {
	case "Check", "Int":
		return document.ToInt(*v)
	case "Float", "Percent", "Rating", "Currency", "Duration":
		return document.ToFloat(*v)
	}
	return *v
}

// SingleValue returns one field of a single doctype.
func (s *Store) SingleValue(ctx context.Context, q DB, doctype, field string) (any, error) {
	d, err := s.GetSingle(ctx, q, doctype)
	if err != nil {
		return nil, err
	}
	return d[field], nil
}

// Value returns one column of a document (nil when missing).
func (s *Store) Value(ctx context.Context, q DB, doctype, name, field string) (any, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return nil, err
	}
	if dt.IsSingle {
		return s.SingleValue(ctx, q, doctype, field)
	}
	if !dt.HasColumn(field) {
		return nil, compat.Validation("Unknown field %s", field)
	}
	rows, err := q.Query(ctx, fmt.Sprintf("SELECT %s FROM %s WHERE name = $1", qi(field), qi(dt.Table())), name)
	if err != nil {
		return nil, err
	}
	docs, err := scanRows(rows, dt)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	return docs[0][field], nil
}
