package compat

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"
)

// Args are the merged request arguments of a method call.
type Args map[string]any

// ParseArgs merges query string, form body and JSON body (later wins).
func ParseArgs(c *echo.Context) (Args, error) {
	a := Args{}
	r := c.Request()
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			a[k] = v[len(v)-1]
		}
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch {
	case ct == "application/json":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			var m map[string]any
			dec := json.NewDecoder(strings.NewReader(string(body)))
			dec.UseNumber()
			if err := dec.Decode(&m); err != nil {
				return nil, Validation("Invalid JSON body")
			}
			for k, v := range m {
				a[k] = v
			}
		}
	case ct == "application/x-www-form-urlencoded":
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		for k, v := range r.PostForm {
			if len(v) > 0 {
				a[k] = v[len(v)-1]
			}
		}
	case ct == "multipart/form-data":
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			return nil, err
		}
		for k, v := range r.MultipartForm.Value {
			if len(v) > 0 {
				a[k] = v[len(v)-1]
			}
		}
	}
	delete(a, "cmd")
	return a, nil
}

// Has reports whether key is present and non-nil.
func (a Args) Has(k string) bool { v, ok := a[k]; return ok && v != nil }

// String returns the value as a string ("" when absent or null).
func (a Args) String(k string) string {
	v, ok := a[k]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// StringPtr returns nil when absent or null.
func (a Args) StringPtr(k string) *string {
	if !a.Has(k) {
		return nil
	}
	s := a.String(k)
	return &s
}

// Int returns the value as int or def.
func (a Args) Int(k string, def int) int {
	v, ok := a[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
		if f, err := x.Float64(); err == nil {
			return int(f)
		}
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		if x == "" {
			return def
		}
		if i, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return int(f)
		}
	}
	return def
}

// Float returns the value as float64 or def.
func (a Args) Float(k string, def float64) float64 {
	v, ok := a[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err == nil {
			return f
		}
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return def
}

// Bool is true for true, 1, "1", "true", "yes".
func (a Args) Bool(k string) bool { return Truthy(a[k]) }

// Truthy implements Frappe's cint()-style truthiness.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case int32:
		return x != 0
	case int16:
		return x != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
	return false
}

// JSON decodes the value into dst, accepting an already-decoded value or a JSON string.
func (a Args) JSON(k string, dst any) error {
	v, ok := a[k]
	if !ok || v == nil {
		return nil
	}
	return DecodeInto(v, dst)
}

// Raw returns the decoded value; JSON strings that look like objects/arrays are parsed.
func (a Args) Raw(k string) any {
	v, ok := a[k]
	if !ok {
		return nil
	}
	if s, ok := v.(string); ok {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			var out any
			dec := json.NewDecoder(strings.NewReader(t))
			dec.UseNumber()
			if dec.Decode(&out) == nil {
				return out
			}
		}
	}
	return v
}

// DecodeInto converts v (decoded JSON or JSON string) into dst.
func DecodeInto(v any, dst any) error {
	var raw []byte
	if s, ok := v.(string); ok {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") || strings.HasPrefix(t, "\"") {
			raw = []byte(t)
		} else {
			b, _ := json.Marshal(s)
			raw = b
		}
	} else {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		raw = b
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return Validation("Invalid argument: %v", fmt.Sprint(err))
	}
	return nil
}
