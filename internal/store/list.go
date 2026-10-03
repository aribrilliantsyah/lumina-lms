package store

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

// PSQL is the Postgres statement builder.
var PSQL = sq.StatementBuilder.PlaceholderFormat(sq.Dollar)

// Filter is one condition.
type Filter struct {
	Field string
	Op    string
	Value any
}

var validOps = map[string]bool{
	"=": true, "!=": true, ">": true, "<": true, ">=": true, "<=": true,
	"like": true, "not like": true, "in": true, "not in": true, "is": true, "between": true,
	"timespan": false,
}

func decodeRaw(raw any) (any, error) {
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		var v any
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return nil, compat.Validation("Invalid filters")
		}
		return v, nil
	}
	return raw, nil
}

// ParseFilters accepts dict, list of triples/quads, or JSON string.
func ParseFilters(dt *schema.DocType, raw any) ([]Filter, error) {
	v, err := decodeRaw(raw)
	if err != nil || v == nil {
		return nil, err
	}
	var out []Filter
	add := func(field, op string, val any) error {
		op = strings.ToLower(strings.TrimSpace(op))
		if op == "==" {
			op = "="
		}
		if !validOps[op] {
			return compat.Validation("Invalid operator %s", op)
		}
		field = normalizeField(field)
		if !dt.HasColumn(field) {
			return compat.Validation("Unknown field %s in filters", field)
		}
		out = append(out, Filter{Field: field, Op: op, Value: val})
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if arr, ok := val.([]any); ok && len(arr) == 2 {
				if op, ok := arr[0].(string); ok && validOps[strings.ToLower(op)] {
					if err := add(k, op, arr[1]); err != nil {
						return nil, err
					}
					continue
				}
			}
			if err := add(k, "=", val); err != nil {
				return nil, err
			}
		}
	case []any:
		for _, e := range x {
			arr, ok := e.([]any)
			if !ok {
				return nil, compat.Validation("Invalid filters")
			}
			switch len(arr) {
			case 3:
				if err := add(fmt.Sprint(arr[0]), fmt.Sprint(arr[1]), arr[2]); err != nil {
					return nil, err
				}
			case 4:
				if err := add(fmt.Sprint(arr[1]), fmt.Sprint(arr[2]), arr[3]); err != nil {
					return nil, err
				}
			default:
				return nil, compat.Validation("Invalid filters")
			}
		}
	case string:
		// a bare name
		out = append(out, Filter{Field: "name", Op: "=", Value: x})
	default:
		return nil, compat.Validation("Invalid filters")
	}
	return out, nil
}

var tabPrefix = regexp.MustCompile("^`?tab[^`]*`?\\.")

func normalizeField(f string) string {
	f = strings.TrimSpace(f)
	f = tabPrefix.ReplaceAllString(f, "")
	return strings.Trim(f, "`\"")
}

// ParseFields accepts "*", list, or JSON string.
func ParseFields(dt *schema.DocType, raw any) ([]string, error) {
	if s, ok := raw.(string); ok && !strings.HasPrefix(strings.TrimSpace(s), "[") {
		raw = []any{s}
	}
	v, err := decodeRaw(raw)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return []string{"name"}, nil
	}
	arr, ok := v.([]any)
	if !ok {
		if ss, ok2 := v.([]string); ok2 {
			for _, s := range ss {
				arr = append(arr, s)
			}
		} else {
			return nil, compat.Validation("Invalid fields")
		}
	}
	var out []string
	for _, e := range arr {
		f := normalizeField(fmt.Sprint(e))
		if f == "*" {
			out = append(out, "*")
			continue
		}
		// allow "field as alias" only when alias == field
		if parts := strings.Fields(f); len(parts) == 3 && strings.EqualFold(parts[1], "as") {
			if parts[0] != parts[2] {
				return nil, compat.Validation("Field aliases are not supported: %s", f)
			}
			f = parts[0]
		}
		if !dt.HasColumn(f) {
			if fld, ok := dt.Field(f); ok && schema.IsTableType(fld.Fieldtype) {
				continue
			}
			return nil, compat.Validation("Unknown field %s", f)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		out = []string{"name"}
	}
	return out, nil
}

var orderPart = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)(?:\s+(asc|desc))?$`)

// ParseOrderBy validates "field [asc|desc], ..." or returns the doctype default.
func ParseOrderBy(dt *schema.DocType, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		f := dt.SortField
		if f == "" || !dt.HasColumn(f) {
			f = "modified"
		}
		o := strings.ToUpper(dt.SortOrder)
		if o != "ASC" {
			o = "DESC"
		}
		return qi(f) + " " + o, nil
	}
	var parts []string
	for _, p := range strings.Split(raw, ",") {
		p = normalizeField(strings.TrimSpace(p))
		p = strings.Join(strings.Fields(p), " ")
		m := orderPart.FindStringSubmatch(p)
		if m == nil {
			lower := strings.Fields(p)
			if len(lower) == 2 {
				m = orderPart.FindStringSubmatch(lower[0] + " " + strings.ToLower(lower[1]))
			}
		}
		if m == nil {
			return "", compat.Validation("Invalid order_by %s", raw)
		}
		field := m[1]
		if !dt.HasColumn(field) {
			return "", compat.Validation("Unknown field %s in order_by", field)
		}
		dir := "ASC"
		if m[2] == "desc" {
			dir = "DESC"
		}
		parts = append(parts, qi(field)+" "+dir)
	}
	return strings.Join(parts, ", "), nil
}

// ListQuery describes a list read.
type ListQuery struct {
	Doctype   string
	Fields    []string
	Filters   []Filter
	OrFilters []Filter
	OrderBy   string
	Start     int
	Limit     int
	Parent    string
	Where     sq.Sqlizer
	Distinct  bool
}

func colExpr(dt *schema.DocType, f string) string { return qi(dt.Table()) + "." + qi(f) }

func filterSql(dt *schema.DocType, f Filter) (sq.Sqlizer, error) {
	col := colExpr(dt, f.Field)
	ft := dt.FieldType(f.Field)
	conv := func(v any) (any, error) {
		if f.Field == "docstatus" || f.Field == "idx" {
			return document.ToInt(v), nil
		}
		if s, ok := v.(string); ok && s == "" && ft != "Data" && ft != "Link" && ft != "Select" {
			return nil, nil
		}
		return ToDB(ft, v)
	}
	switch f.Op {
	case "=", "!=", ">", "<", ">=", "<=":
		v, err := conv(f.Value)
		if err != nil {
			return nil, err
		}
		if v == nil {
			if f.Op == "=" {
				return sq.Expr(col + " IS NULL"), nil
			}
			if f.Op == "!=" {
				return sq.Expr(col + " IS NOT NULL"), nil
			}
		}
		if f.Op == "!=" {
			return sq.Expr("("+col+" IS DISTINCT FROM ?)", v), nil
		}
		return sq.Expr(col+" "+f.Op+" ?", v), nil
	case "like", "not like":
		s := document.ToString(f.Value)
		if f.Op == "like" {
			return sq.Expr(col+"::text ILIKE ?", s), nil
		}
		return sq.Expr("("+col+" IS NULL OR "+col+"::text NOT ILIKE ?)", s), nil
	case "in", "not in":
		vals := toList(f.Value)
		if len(vals) == 0 {
			if f.Op == "in" {
				return sq.Expr("FALSE"), nil
			}
			return sq.Expr("TRUE"), nil
		}
		conv2 := make([]any, 0, len(vals))
		for _, v := range vals {
			cv, err := conv(v)
			if err != nil {
				return nil, err
			}
			conv2 = append(conv2, cv)
		}
		ph := strings.TrimSuffix(strings.Repeat("?,", len(conv2)), ",")
		if f.Op == "in" {
			return sq.Expr(col+" IN ("+ph+")", conv2...), nil
		}
		return sq.Expr("("+col+" IS NULL OR "+col+" NOT IN ("+ph+"))", conv2...), nil
	case "is":
		s := strings.ToLower(document.ToString(f.Value))
		empty := col + " IS NULL"
		if ft == "Data" || ft == "Link" || ft == "Text" || ft == "Small Text" || ft == "Select" || ft == "" {
			empty = "(" + col + " IS NULL OR " + col + "::text = '')"
		}
		if s == "set" {
			return sq.Expr("NOT " + empty), nil
		}
		return sq.Expr(empty), nil
	case "between":
		vals := toList(f.Value)
		if len(vals) != 2 {
			return nil, compat.Validation("between needs two values")
		}
		a, err := conv(vals[0])
		if err != nil {
			return nil, err
		}
		b, err := conv(vals[1])
		if err != nil {
			return nil, err
		}
		return sq.Expr(col+" BETWEEN ? AND ?", a, b), nil
	}
	return nil, compat.Validation("Invalid operator %s", f.Op)
}

func toList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case string:
		if strings.HasPrefix(strings.TrimSpace(x), "[") {
			var arr []any
			if json.Unmarshal([]byte(x), &arr) == nil {
				return arr
			}
		}
		var out []any
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	case nil:
		return nil
	}
	return []any{v}
}

// BuildWhere converts filters to an AND condition.
func BuildWhere(dt *schema.DocType, filters []Filter) (sq.And, error) {
	and := sq.And{}
	for _, f := range filters {
		c, err := filterSql(dt, f)
		if err != nil {
			return nil, err
		}
		and = append(and, c)
	}
	return and, nil
}

func (s *Store) listBuilder(lq ListQuery, cols []string) (sq.SelectBuilder, *schema.DocType, error) {
	dt, err := s.Meta(lq.Doctype)
	if err != nil {
		return sq.SelectBuilder{}, nil, err
	}
	b := PSQL.Select(cols...).From(qi(dt.Table()))
	where, err := BuildWhere(dt, lq.Filters)
	if err != nil {
		return b, nil, err
	}
	if len(where) > 0 {
		b = b.Where(where)
	}
	if len(lq.OrFilters) > 0 {
		or := sq.Or{}
		for _, f := range lq.OrFilters {
			c, err := filterSql(dt, f)
			if err != nil {
				return b, nil, err
			}
			or = append(or, c)
		}
		b = b.Where(or)
	}
	if lq.Parent != "" && dt.IsTable {
		b = b.Where(sq.Eq{colExpr(dt, "parenttype"): lq.Parent})
	}
	if lq.Where != nil {
		b = b.Where(lq.Where)
	}
	return b, dt, nil
}

// List runs a list query (scalar fields only).
func (s *Store) List(ctx context.Context, q DB, lq ListQuery) ([]document.Doc, error) {
	dt, err := s.Meta(lq.Doctype)
	if err != nil {
		return nil, err
	}
	fields := lq.Fields
	if len(fields) == 0 {
		fields = []string{"name"}
	}
	var cols []string
	for _, f := range fields {
		if f == "*" {
			for _, c := range selectCols(dt) {
				cols = append(cols, qi(dt.Table())+"."+c)
			}
			continue
		}
		cols = append(cols, colExpr(dt, f)+" AS "+qi(f))
	}
	b, dt, err := s.listBuilder(lq, cols)
	if err != nil {
		return nil, err
	}
	if lq.Distinct {
		b = b.Distinct()
	}
	order, err := ParseOrderBy(dt, lq.OrderBy)
	if err != nil {
		return nil, err
	}
	b = b.OrderBy(order)
	if lq.Limit > 0 {
		b = b.Limit(uint64(lq.Limit))
	}
	if lq.Start > 0 {
		b = b.Offset(uint64(lq.Start))
	}
	sqlStr, args, err := b.ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	docs, err := scanRows(rows, dt)
	if docs == nil {
		docs = []document.Doc{}
	}
	return docs, err
}

// Count counts rows matching a list query.
func (s *Store) Count(ctx context.Context, q DB, lq ListQuery) (int64, error) {
	b, _, err := s.listBuilder(lq, []string{"count(*)"})
	if err != nil {
		return 0, err
	}
	sqlStr, args, err := b.ToSql()
	if err != nil {
		return 0, err
	}
	var n int64
	err = q.QueryRow(ctx, sqlStr, args...).Scan(&n)
	return n, err
}

// Pluck returns one column of matching rows as strings.
func (s *Store) Pluck(ctx context.Context, q DB, doctype, field string, filters []Filter) ([]string, error) {
	rows, err := s.List(ctx, q, ListQuery{Doctype: doctype, Fields: []string{field}, Filters: filters})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Str(field))
	}
	return out, nil
}

// Eq is a helper to build equality filters from a map.
func Eq(m map[string]any) []Filter {
	out := make([]Filter, 0, len(m))
	for k, v := range m {
		out = append(out, Filter{Field: k, Op: "=", Value: v})
	}
	return out
}
