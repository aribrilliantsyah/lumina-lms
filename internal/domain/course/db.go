package course

import (
	"context"
	"time"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
	"lms/internal/store"
)

func db(ctx context.Context, p *platform.Platform) store.DB { return p.Model.DB(ctx) }

// queryMaps runs sql and returns each row as a Doc keyed by column name, with
// values normalised the way the store returns them.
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

// pluck returns the first column of every row as strings (NULL rows skipped).
func pluck(ctx context.Context, q store.DB, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v *string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if v != nil {
			out = append(out, *v)
		}
	}
	return out, rows.Err()
}

func exists(ctx context.Context, q store.DB, sql string, args ...any) bool {
	var ok bool
	_ = q.QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}

func count(ctx context.Context, q store.DB, sql string, args ...any) int64 {
	var n int64
	_ = q.QueryRow(ctx, sql, args...).Scan(&n)
	return n
}

// tableExists reports whether a table exists (doctypes of other areas may be absent).
func tableExists(ctx context.Context, q store.DB, table string) bool {
	return exists(ctx, q, `SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`, table)
}

// isNewDoc mirrors doc.is_new(): unsaved docs carry no creation stamp.
func isNewDoc(d document.Doc) bool { return d.Str("creation") == "" }

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
