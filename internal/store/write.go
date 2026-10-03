package store

import (
	"context"
	"fmt"
	"strings"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

// internal keys accepted on input but never stored.
var ignoredKeys = map[string]bool{
	"doctype": true, "__islocal": true, "__unsaved": true, "__last_sync_on": true,
	"__onload": true, "__allow_name": true, "_user_tags": true, "_comments": true,
	"_assign": true, "_liked_by": true, "_seen": true, "__run_link_triggers": true,
	"__newname": true, "__unedited": true,
}

// IgnoredKey reports whether k is a framework-internal key.
func IgnoredKey(k string) bool { return ignoredKeys[k] || strings.HasPrefix(k, "__") }

func label(f schema.Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.Fieldname
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

// Insert creates a document (and children).
func (s *Store) Insert(ctx context.Context, q DB, a actor.Actor, d document.Doc) (document.Doc, error) {
	dt, err := s.Meta(d.Doctype())
	if err != nil {
		return nil, err
	}
	if dt.IsSingle {
		return s.Update(ctx, q, a, dt.Name, dt.Name, d)
	}
	for k := range d {
		if IgnoredKey(k) || dt.IsStandard(k) {
			continue
		}
		f, ok := dt.Field(k)
		if !ok {
			return nil, compat.Validation("Unknown field %s for %s", k, dt.Name)
		}
		_ = f
	}
	now := s.Now()
	out := d.Clone()
	for _, f := range dt.DataFields() {
		if _, ok := out[f.Fieldname]; !ok || out[f.Fieldname] == nil {
			if def := f.DefaultString(); def != "" && def != "Today" && def != "Now" && !strings.HasPrefix(def, "eval:") && !strings.HasPrefix(def, "__") {
				out[f.Fieldname] = def
			} else if def == "Today" || def == "Now" {
				out[f.Fieldname] = now
			}
		}
	}
	for _, f := range dt.DataFields() {
		if bool(f.Reqd) && isEmpty(out[f.Fieldname]) && f.Fieldtype != "Check" {
			return nil, compat.Mandatory("%s: %s is mandatory", dt.Name, label(f))
		}
	}
	name := strings.TrimSpace(out.Str("name"))
	if name == "" || dt.Autoname != "" && !strings.EqualFold(dt.Autoname, "prompt") {
		n, err := s.NewName(ctx, q, dt, out)
		if err != nil {
			return nil, err
		}
		name = n
	}
	out["name"] = name
	out["owner"] = firstNonEmpty(out.Str("owner"), a.User)
	out["creation"] = now
	out["modified"] = now
	out["modified_by"] = a.User
	if !out.Has("docstatus") {
		out["docstatus"] = 0
	}
	if err := s.insertRow(ctx, q, dt, out); err != nil {
		return nil, mapPgErr(dt.Name, err)
	}
	for _, tf := range dt.TableFields() {
		kids := out.Children(tf.Fieldname)
		if err := s.replaceChildren(ctx, q, a, dt, name, tf, kids, true); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, q, dt.Name, name)
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func (s *Store) insertRow(ctx context.Context, q DB, dt *schema.DocType, d document.Doc) error {
	cols := []string{}
	ph := []string{}
	args := []any{}
	add := func(col string, v any) {
		args = append(args, v)
		cols = append(cols, qi(col))
		ph = append(ph, fmt.Sprintf("$%d", len(args)))
	}
	for _, c := range schema.StandardFieldNames {
		v, err := ToDB(dt.FieldType(c), d[c])
		if err != nil {
			return err
		}
		if c == "docstatus" || c == "idx" {
			v = document.ToInt(d[c])
		}
		add(c, v)
	}
	if dt.IsTable {
		for _, c := range schema.ChildFieldNames {
			add(c, nilIfEmpty(d.Str(c)))
		}
	}
	seen := map[string]bool{}
	for _, f := range dt.DataFields() {
		if dt.IsStandard(f.Fieldname) || seen[f.Fieldname] {
			continue
		}
		seen[f.Fieldname] = true
		v, ok := d[f.Fieldname]
		if !ok && f.Fieldtype != "Check" {
			continue
		}
		dbv, err := ToDB(f.Fieldtype, v)
		if err != nil {
			return err
		}
		add(f.Fieldname, dbv)
	}
	_, err := q.Exec(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qi(dt.Table()), strings.Join(cols, ", "), strings.Join(ph, ", ")), args...)
	return err
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// replaceChildren syncs child rows of tf under parent.
func (s *Store) replaceChildren(ctx context.Context, q DB, a actor.Actor, pdt *schema.DocType, parent string, tf schema.Field, kids []document.Doc, fresh bool) error {
	cdt, ok := s.Reg.Get(tf.Options)
	if !ok {
		return nil
	}
	existing := map[string]bool{}
	if !fresh {
		rows, err := q.Query(ctx, fmt.Sprintf("SELECT name FROM %s WHERE parent = $1 AND parenttype = $2 AND parentfield = $3", qi(cdt.Table())), parent, pdt.Name, tf.Fieldname)
		if err != nil {
			return err
		}
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			existing[n] = true
		}
		rows.Close()
	}
	keep := map[string]bool{}
	now := s.Now()
	for i, k := range kids {
		row := k.Clone()
		row["doctype"] = cdt.Name
		name := row.Str("name")
		if name != "" && !existing[name] {
			// a row named that already exists elsewhere is a move: refuse.
			var p, pt string
			err := q.QueryRow(ctx, fmt.Sprintf("SELECT coalesce(parent,''), coalesce(parenttype,'') FROM %s WHERE name = $1", qi(cdt.Table())), name).Scan(&p, &pt)
			if err == nil && (p != parent || pt != pdt.Name) {
				return compat.Permission("Row %s does not belong to %s %s", name, pdt.Name, parent)
			}
			if err == nil {
				existing[name] = true
			}
		}
		row["parent"] = parent
		row["parenttype"] = pdt.Name
		row["parentfield"] = tf.Fieldname
		row["idx"] = i + 1
		row["modified"] = now
		row["modified_by"] = a.User
		if name != "" && existing[name] {
			keep[name] = true
			vals := document.Doc{}
			for kk, v := range row {
				if IgnoredKey(kk) || kk == "name" || kk == "owner" || kk == "creation" {
					continue
				}
				if !cdt.HasColumn(kk) {
					if _, isField := cdt.Field(kk); !isField {
						return compat.Validation("Unknown field %s for %s", kk, cdt.Name)
					}
					continue
				}
				vals[kk] = v
			}
			if err := s.updateRow(ctx, q, cdt, name, vals); err != nil {
				return mapPgErr(cdt.Name, err)
			}
			continue
		}
		for kk := range row {
			if IgnoredKey(kk) || cdt.IsStandard(kk) {
				continue
			}
			if _, ok := cdt.Field(kk); !ok {
				return compat.Validation("Unknown field %s for %s", kk, cdt.Name)
			}
		}
		for _, f := range cdt.DataFields() {
			if _, ok := row[f.Fieldname]; !ok {
				if def := f.DefaultString(); def != "" && !strings.HasPrefix(def, "eval:") {
					row[f.Fieldname] = def
				}
			}
		}
		if name == "" {
			if cdt.Autoname == "autoincrement" {
				n, err := s.NewName(ctx, q, cdt, row)
				if err != nil {
					return err
				}
				name = n
			} else {
				name = RandomHash(10)
			}
		}
		row["name"] = name
		row["owner"] = a.User
		row["creation"] = now
		row["docstatus"] = 0
		if err := s.insertRow(ctx, q, cdt, row); err != nil {
			return mapPgErr(cdt.Name, err)
		}
		keep[name] = true
	}
	for n := range existing {
		if !keep[n] {
			if _, err := q.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE name = $1", qi(cdt.Table())), n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) updateRow(ctx context.Context, q DB, dt *schema.DocType, name string, vals document.Doc) error {
	sets := []string{}
	args := []any{}
	for k, v := range vals {
		if k == "name" || !dt.HasColumn(k) {
			continue
		}
		dbv, err := ToDB(dt.FieldType(k), v)
		if err != nil {
			return err
		}
		if k == "docstatus" || k == "idx" {
			dbv = document.ToInt(v)
		}
		args = append(args, dbv)
		sets = append(sets, fmt.Sprintf("%s = $%d", qi(k), len(args)))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, name)
	_, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s WHERE name = $%d", qi(dt.Table()), strings.Join(sets, ", "), len(args)), args...)
	return err
}

// Update sets the given fields; table fields replace the child set.
func (s *Store) Update(ctx context.Context, q DB, a actor.Actor, doctype, name string, values document.Doc) (document.Doc, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	if dt.IsSingle {
		for k, v := range values {
			if IgnoredKey(k) || k == "name" {
				continue
			}
			f, ok := dt.Field(k)
			if !ok {
				if dt.IsStandard(k) {
					continue
				}
				return nil, compat.Validation("Unknown field %s for %s", k, dt.Name)
			}
			if schema.IsTableType(f.Fieldtype) {
				if err := s.replaceChildren(ctx, q, a, dt, dt.Name, f, document.ToDocs(v), false); err != nil {
					return nil, err
				}
				continue
			}
			if _, has := schema.ColumnType(f.Fieldtype); !has {
				continue
			}
			var sv *string
			if v != nil {
				str := document.ToString(v)
				if f.Fieldtype == "Check" {
					if compat.Truthy(v) {
						str = "1"
					} else {
						str = "0"
					}
				}
				sv = &str
			}
			if _, err := q.Exec(ctx, `INSERT INTO singles(doctype, field, value) VALUES ($1,$2,$3)
				ON CONFLICT (doctype, field) DO UPDATE SET value = EXCLUDED.value`, dt.Name, k, sv); err != nil {
				return nil, err
			}
		}
		_, _ = q.Exec(ctx, `INSERT INTO singles(doctype, field, value) VALUES ($1,'modified',$2)
			ON CONFLICT (doctype, field) DO UPDATE SET value = EXCLUDED.value`, dt.Name, compat.FormatDatetime(now))
		return s.GetSingle(ctx, q, dt.Name)
	}
	scalars := document.Doc{}
	for k, v := range values {
		if IgnoredKey(k) || k == "name" || k == "owner" || k == "creation" {
			continue
		}
		f, ok := dt.Field(k)
		if ok && schema.IsTableType(f.Fieldtype) {
			if err := s.replaceChildren(ctx, q, a, dt, name, f, document.ToDocs(v), false); err != nil {
				return nil, err
			}
			continue
		}
		if !ok && !dt.IsStandard(k) {
			return nil, compat.Validation("Unknown field %s for %s", k, dt.Name)
		}
		if !dt.HasColumn(k) {
			continue
		}
		if ok && bool(f.Reqd) && isEmpty(v) && f.Fieldtype != "Check" {
			return nil, compat.Mandatory("%s: %s is mandatory", dt.Name, label(f))
		}
		scalars[k] = v
	}
	scalars["modified"] = now
	scalars["modified_by"] = a.User
	if err := s.updateRow(ctx, q, dt, name, scalars); err != nil {
		return nil, mapPgErr(dt.Name, err)
	}
	return s.Get(ctx, q, dt.Name, name)
}

// SetValue updates columns without touching modified (db_set style).
func (s *Store) SetValue(ctx context.Context, q DB, doctype, name string, values document.Doc) error {
	dt, err := s.Meta(doctype)
	if err != nil {
		return err
	}
	if dt.IsSingle {
		_, err := s.Update(ctx, q, actorSystem(), doctype, doctype, values)
		return err
	}
	return mapPgErr(dt.Name, s.updateRow(ctx, q, dt, name, values))
}

func actorSystem() actor.Actor { return actor.System }

// Delete removes a document and its children, refusing when linked.
func (s *Store) Delete(ctx context.Context, q DB, doctype, name string) error {
	dt, err := s.Meta(doctype)
	if err != nil {
		return err
	}
	if err := s.CheckNoLinks(ctx, q, doctype, name); err != nil {
		return err
	}
	return s.ForceDelete(ctx, q, dt, name)
}

// ForceDelete removes without the link check.
func (s *Store) ForceDelete(ctx context.Context, q DB, dt *schema.DocType, name string) error {
	for _, tf := range dt.TableFields() {
		cdt, ok := s.Reg.Get(tf.Options)
		if !ok {
			continue
		}
		if _, err := q.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE parent = $1 AND parenttype = $2", qi(cdt.Table())), name, dt.Name); err != nil {
			return err
		}
	}
	tag, err := q.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE name = $1", qi(dt.Table())), name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return compat.NotFound("%s %s not found", dt.Name, name)
	}
	return nil
}

// CheckNoLinks returns LinkExists when another doc links to this one.
func (s *Store) CheckNoLinks(ctx context.Context, q DB, doctype, name string) error {
	for _, l := range s.Reg.LinksTo(doctype) {
		ldt, _ := s.Reg.Get(l[0])
		if ldt == nil || ldt.IsSingle || ldt.Name == doctype {
			continue
		}
		var parent, lname string
		err := q.QueryRow(ctx, fmt.Sprintf("SELECT name, %s FROM %s WHERE %s = $1 LIMIT 1",
			parentExpr(ldt), qi(ldt.Table()), qi(l[1])), name).Scan(&lname, &parent)
		if err == nil {
			if ldt.IsTable {
				return compat.LinkExists("Cannot delete or cancel because %s %s is linked with %s", doctype, name, parent)
			}
			return compat.LinkExists("Cannot delete or cancel because %s %s is linked with %s %s", doctype, name, ldt.Name, lname)
		}
	}
	return nil
}

func parentExpr(dt *schema.DocType) string {
	if dt.IsTable {
		return "coalesce(parenttype || ' ' || parent, '')"
	}
	return "''"
}

// Rename changes a document's name and updates all links.
func (s *Store) Rename(ctx context.Context, q DB, doctype, oldName, newName string) error {
	dt, err := s.Meta(doctype)
	if err != nil {
		return err
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return compat.Validation("New name is required")
	}
	if ok, _ := s.Exists(ctx, q, doctype, newName); ok {
		return compat.Duplicate("%s %s already exists", doctype, newName)
	}
	if _, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET name = $1 WHERE name = $2", qi(dt.Table())), newName, oldName); err != nil {
		return err
	}
	for _, tf := range dt.TableFields() {
		cdt, ok := s.Reg.Get(tf.Options)
		if !ok {
			continue
		}
		if _, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET parent = $1 WHERE parent = $2 AND parenttype = $3", qi(cdt.Table())), newName, oldName, dt.Name); err != nil {
			return err
		}
	}
	for _, l := range s.Reg.LinksTo(doctype) {
		ldt, _ := s.Reg.Get(l[0])
		if ldt == nil || ldt.IsSingle {
			continue
		}
		if _, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", qi(ldt.Table()), qi(l[1]), qi(l[1])), newName, oldName); err != nil {
			return err
		}
	}
	return nil
}
