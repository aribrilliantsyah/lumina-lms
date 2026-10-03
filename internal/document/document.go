// Package document defines the dynamic document type.
package document

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Doc is a dynamic document keyed by fieldname.
type Doc map[string]any

// AsMap lets compat.Normalize walk the document.
func (d Doc) AsMap() map[string]any { return map[string]any(d) }

// Doctype returns d["doctype"].
func (d Doc) Doctype() string { return d.Str("doctype") }

// Name returns d["name"].
func (d Doc) Name() string { return d.Str("name") }

// Str returns the value as string ("" when nil).
func (d Doc) Str(k string) string { return ToString(d[k]) }

// Int returns the value as int64.
func (d Doc) Int(k string) int64 { return ToInt(d[k]) }

// Float returns the value as float64.
func (d Doc) Float(k string) float64 { return ToFloat(d[k]) }

// Bool is true for 1/"1"/true.
func (d Doc) Bool(k string) bool {
	return ToInt(d[k]) != 0 || d[k] == true || strings.EqualFold(d.Str(k), "true")
}

// Has reports whether k is present.
func (d Doc) Has(k string) bool { _, ok := d[k]; return ok }

// Children returns child rows of a table field.
func (d Doc) Children(field string) []Doc {
	return ToDocs(d[field])
}

// Clone returns a shallow copy (children slices copied).
func (d Doc) Clone() Doc {
	out := make(Doc, len(d))
	for k, v := range d {
		if kids, ok := v.([]Doc); ok {
			cp := make([]Doc, len(kids))
			for i, c := range kids {
				cp[i] = c.Clone()
			}
			out[k] = cp
			continue
		}
		out[k] = v
	}
	return out
}

// Pick returns a new doc with only keys.
func (d Doc) Pick(keys ...string) Doc {
	out := Doc{}
	for _, k := range keys {
		if v, ok := d[k]; ok {
			out[k] = v
		}
	}
	return out
}

// ToDocs converts []any / []map / []Doc into []Doc.
func ToDocs(v any) []Doc {
	switch x := v.(type) {
	case []Doc:
		return x
	case []map[string]any:
		out := make([]Doc, len(x))
		for i, m := range x {
			out[i] = Doc(m)
		}
		return out
	case []any:
		out := make([]Doc, 0, len(x))
		for _, e := range x {
			switch m := e.(type) {
			case map[string]any:
				out = append(out, Doc(m))
			case Doc:
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// ToString converts scalars to string.
func ToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case json.Number:
		return x.String()
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case time.Time:
		return x.Format("2006-01-02 15:04:05.999999")
	case pgtype.Numeric:
		f, _ := x.Float64Value()
		return strconv.FormatFloat(f.Float64, 'f', -1, 64)
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(v)
}

// ToInt converts scalars to int64.
func ToInt(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case int:
		return int64(x)
	case int64:
		return x
	case int32:
		return int64(x)
	case int16:
		return int64(x)
	case float64:
		return int64(x)
	case float32:
		return int64(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return int64(f)
	case string:
		s := strings.TrimSpace(x)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f)
		}
		if strings.EqualFold(s, "true") {
			return 1
		}
	case pgtype.Numeric:
		f, _ := x.Float64Value()
		return int64(f.Float64)
	case *big.Int:
		return x.Int64()
	}
	return 0
}

// ToFloat converts scalars to float64.
func ToFloat(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case int16:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	case pgtype.Numeric:
		f, _ := x.Float64Value()
		return f.Float64
	case bool:
		if x {
			return 1
		}
	}
	return 0
}
