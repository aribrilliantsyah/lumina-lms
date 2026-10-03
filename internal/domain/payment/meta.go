package payment

import (
	"encoding/json"
	"io/fs"
	"strings"
	"sync"

	"lms/internal/schema"
)

// rawField is a DocField as written in the doctype JSON, including the keys the
// shared schema.Field does not keep (description).
type rawField struct {
	Fieldname   string `json:"fieldname"`
	Fieldtype   string `json:"fieldtype"`
	Label       string `json:"label"`
	Options     string `json:"options"`
	Default     any    `json:"default"`
	Reqd        any    `json:"reqd"`
	Description string `json:"description"`
}

func (f rawField) reqd() int {
	switch v := f.Reqd.(type) {
	case float64:
		if v != 0 {
			return 1
		}
	case bool:
		if v {
			return 1
		}
	case string:
		if v == "1" || v == "true" {
			return 1
		}
	}
	return 0
}

func (f rawField) defaultValue() any {
	switch v := f.Default.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		return v
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

var (
	rawMetaOnce sync.Once
	rawMeta     map[string][]rawField
)

// rawFields returns the fields of doctype in declaration order (nil when unknown).
func rawFields(doctype string) ([]rawField, bool) {
	rawMetaOnce.Do(func() {
		rawMeta = map[string][]rawField{}
		_ = fs.WalkDir(schema.Embedded, "doctypes", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
				return nil
			}
			b, err := fs.ReadFile(schema.Embedded, path)
			if err != nil {
				return nil
			}
			var dt struct {
				Name   string     `json:"name"`
				Fields []rawField `json:"fields"`
			}
			if json.Unmarshal(b, &dt) == nil && dt.Name != "" {
				rawMeta[dt.Name] = dt.Fields
			}
			return nil
		})
	})
	f, ok := rawMeta[doctype]
	return f, ok
}

// fieldMeta ports utils.get_field_meta.
func fieldMeta(doctype string, fieldnames ...string) map[string]any {
	out := map[string]any{}
	fields, _ := rawFields(doctype)
	for _, name := range fieldnames {
		for _, f := range fields {
			if f.Fieldname != name {
				continue
			}
			var desc any
			if f.Description != "" {
				desc = f.Description
			}
			out[name] = map[string]any{"reqd": f.reqd(), "default": f.defaultValue(), "description": desc}
			break
		}
	}
	return out
}
