package assessment

import (
	"context"
	"time"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/store"
)

// queryMaps returns rows as Docs keyed by column, normalised like the store
// (ints as int64, timestamps as compat.Datetime, dates as compat.Date).
func queryMaps(ctx context.Context, q store.DB, sql string, args ...any) ([]document.Doc, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fds := rows.FieldDescriptions()
	out := []document.Doc{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		d := document.Doc{}
		for i, fd := range fds {
			d[fd.Name] = normalizeValue(fd.DataTypeOID, vals[i])
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const oidDate = 1082

func normalizeValue(oid uint32, v any) any {
	switch x := v.(type) {
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case time.Time:
		if oid == oidDate {
			return compat.Date(x)
		}
		return compat.Datetime(x)
	}
	return v
}

// queryMap returns the first row or nil.
func queryMap(ctx context.Context, q store.DB, sql string, args ...any) (document.Doc, error) {
	rows, err := queryMaps(ctx, q, sql, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// scalar returns the first column of the first row as a string ("" for none/NULL).
func scalar(ctx context.Context, q store.DB, sql string, args ...any) string {
	var v *string
	if err := q.QueryRow(ctx, sql, args...).Scan(&v); err != nil || v == nil {
		return ""
	}
	return *v
}

// nullable returns nil for "" (a missing frappe.db.get_value).
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func exists(ctx context.Context, q store.DB, sql string, args ...any) bool {
	var ok bool
	_ = q.QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}
