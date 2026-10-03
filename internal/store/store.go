// Package store is the generic, metadata-driven document store.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

// DB is satisfied by *pgxpool.Pool, *pgx.Conn and pgx.Tx.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store reads and writes documents according to schema metadata.
type Store struct {
	Reg *schema.Registry
	Now func() time.Time
}

// New returns a store.
func New(r *schema.Registry) *Store {
	return &Store{Reg: r, Now: func() time.Time { return time.Now().Truncate(time.Microsecond) }}
}

func qi(id string) string { return pgx.Identifier{id}.Sanitize() }

// QI quotes an identifier.
func QI(id string) string { return qi(id) }

// Meta returns the doctype meta or a NotFound error.
func (s *Store) Meta(doctype string) (*schema.DocType, error) {
	dt, ok := s.Reg.Get(doctype)
	if !ok {
		return nil, compat.NotFound("DocType %s not found", doctype)
	}
	return dt, nil
}

// RandomHash returns n lowercase hex chars.
func RandomHash(n int) string {
	b := make([]byte, (n+1)/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

// ToDB converts a JSON-ish value to a value pgx can bind for the fieldtype.
func ToDB(fieldtype string, v any) (any, error) {
	if v == nil {
		if fieldtype == "Check" {
			return int16(0), nil
		}
		return nil, nil
	}
	switch fieldtype {
	case "Check":
		if compat.Truthy(v) {
			return int16(1), nil
		}
		return int16(0), nil
	case "Int":
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		return document.ToInt(v), nil
	case "Float", "Percent", "Rating", "Duration", "Currency":
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		return document.ToFloat(v), nil
	case "Date", "Datetime":
		switch x := v.(type) {
		case time.Time:
			return x, nil
		case compat.Date:
			return time.Time(x), nil
		case compat.Datetime:
			return time.Time(x), nil
		case string:
			if strings.TrimSpace(x) == "" {
				return nil, nil
			}
			t, err := compat.ParseDatetime(x)
			if err != nil {
				return nil, compat.Validation("Invalid %s value %q", fieldtype, x)
			}
			return t, nil
		}
		return nil, compat.Validation("Invalid %s value", fieldtype)
	case "Time":
		switch x := v.(type) {
		case string:
			if strings.TrimSpace(x) == "" {
				return nil, nil
			}
			d, err := compat.ParseTime(x)
			if err != nil {
				return nil, compat.Validation("Invalid time %q", x)
			}
			return pgtype.Time{Microseconds: d.Microseconds(), Valid: true}, nil
		case time.Duration:
			return pgtype.Time{Microseconds: x.Microseconds(), Valid: true}, nil
		case compat.Time:
			return pgtype.Time{Microseconds: time.Duration(x).Microseconds(), Valid: true}, nil
		case pgtype.Time:
			return x, nil
		}
		return nil, compat.Validation("Invalid time")
	case "JSON":
		if s, ok := v.(string); ok {
			if strings.TrimSpace(s) == "" {
				return nil, nil
			}
			return s, nil
		}
		b, err := json.Marshal(v)
		return string(b), err
	}
	// text types
	switch x := v.(type) {
	case string:
		return x, nil
	case map[string]any, []any:
		b, _ := json.Marshal(x)
		return string(b), nil
	}
	return document.ToString(v), nil
}

// FromDB converts a scanned value to the JSON-facing value for the fieldtype.
func FromDB(fieldtype string, v any) any {
	if v == nil {
		return nil
	}
	switch fieldtype {
	case "Check", "Int":
		return document.ToInt(v)
	case "Float", "Percent", "Rating", "Duration", "Currency":
		return document.ToFloat(v)
	case "Date":
		if t, ok := v.(time.Time); ok {
			return compat.Date(t)
		}
	case "Datetime":
		if t, ok := v.(time.Time); ok {
			return compat.Datetime(t)
		}
	case "Time":
		if t, ok := v.(pgtype.Time); ok {
			if !t.Valid {
				return nil
			}
			return compat.Time(time.Duration(t.Microseconds) * time.Microsecond)
		}
	case "JSON":
		switch x := v.(type) {
		case string:
			var out any
			if json.Unmarshal([]byte(x), &out) == nil {
				return out
			}
			return x
		case []byte:
			var out any
			if json.Unmarshal(x, &out) == nil {
				return out
			}
		}
		return v
	}
	if t, ok := v.(time.Time); ok {
		return compat.Datetime(t)
	}
	return v
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func mapPgErr(doctype string, err error) error {
	switch pgCode(err) {
	case "23505":
		return compat.Duplicate("%s already exists", doctype)
	}
	return err
}

func scanRows(rows pgx.Rows, dt *schema.DocType) ([]document.Doc, error) {
	defer rows.Close()
	fields := rows.FieldDescriptions()
	var out []document.Doc
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		d := document.Doc{}
		for i, f := range fields {
			col := f.Name
			d[col] = FromDB(dt.FieldType(col), vals[i])
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// selectCols returns the quoted column list for all columns of dt.
func selectCols(dt *schema.DocType) []string {
	cols := []string{}
	for _, c := range schema.StandardFieldNames {
		cols = append(cols, qi(c))
	}
	if dt.IsTable {
		for _, c := range schema.ChildFieldNames {
			cols = append(cols, qi(c))
		}
	}
	seen := map[string]bool{}
	for _, f := range dt.DataFields() {
		if dt.IsStandard(f.Fieldname) || seen[f.Fieldname] {
			continue
		}
		seen[f.Fieldname] = true
		cols = append(cols, qi(f.Fieldname))
	}
	return cols
}

func errf(format string, a ...any) error { return fmt.Errorf(format, a...) }
