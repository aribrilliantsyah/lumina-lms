package lesson

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/store"
)

// queryMaps runs sql and returns each row as a Doc keyed by column name,
// with values normalised the way the store returns them (ints as int64,
// timestamps as compat.Datetime, dates as compat.Date).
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

const (
	oidDate      = 1082
	oidTimestamp = 1114
)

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

// pluck returns the first column of every row as strings (NULL as "").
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
		if v == nil {
			out = append(out, "")
		} else {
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

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// insertChildRow writes one child-table row with an explicit idx, the way
// Frappe's standalone child `.insert()` does (no parent save, no parent hooks).
func insertChildRow(ctx context.Context, q store.DB, table, parent, parenttype, parentfield string, idx int, field, value, owner string) error {
	_, err := q.Exec(ctx, fmt.Sprintf(`INSERT INTO %s(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, %s)
		VALUES ($1, $2, now(), now(), $2, 0, $3, $4, $5, $6, $7)`, store.QI(table), store.QI(field)),
		store.RandomHash(10), owner, idx, parent, parenttype, parentfield, value)
	return err
}

// tableExists reports whether a doctype's table exists (doctypes owned by
// other areas may not be defined yet).
func tableExists(ctx context.Context, q store.DB, table string) bool {
	return exists(ctx, q, `SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`, table)
}

// pyIndex mirrors list.index: the first position of v, or -1.
func pyIndex(xs []string, v string) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return -1
}

// pyRemove mirrors list.remove (first occurrence); ok=false where Python raises ValueError.
func pyRemove(xs []string, v string) ([]string, bool) {
	i := pyIndex(xs, v)
	if i < 0 {
		return xs, false
	}
	return append(append([]string{}, xs[:i]...), xs[i+1:]...), true
}

// pyInsert mirrors list.insert, including clamping and negative indexes.
func pyInsert(xs []string, idx int, v string) []string {
	n := len(xs)
	if idx < 0 {
		idx += n
		if idx < 0 {
			idx = 0
		}
	}
	if idx > n {
		idx = n
	}
	out := make([]string, 0, n+1)
	out = append(out, xs[:idx]...)
	out = append(out, v)
	return append(out, xs[idx:]...)
}
