package schema

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed doctypes
var Embedded embed.FS

// Registry holds every DocType by name.
type Registry struct {
	mu    sync.RWMutex
	types map[string]*DocType
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{types: map[string]*DocType{}} }

// Load reads every DocType JSON under doctypes/.
func Load(fsys fs.FS) (*Registry, error) {
	r := NewRegistry()
	err := fs.WalkDir(fsys, "doctypes", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		var probe struct {
			Doctype string `json:"doctype"`
		}
		if err := json.Unmarshal(b, &probe); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if probe.Doctype != "DocType" {
			return nil
		}
		var dt DocType
		if err := json.Unmarshal(b, &dt); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		r.Add(&dt)
		return nil
	})
	return r, err
}

// Add registers (or replaces) a doctype.
func (r *Registry) Add(dt *DocType) {
	dt.index()
	r.mu.Lock()
	r.types[dt.Name] = dt
	r.mu.Unlock()
}

// Get returns a doctype by name.
func (r *Registry) Get(name string) (*DocType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	dt, ok := r.types[name]
	return dt, ok
}

// MustGet panics when the doctype is unknown.
func (r *Registry) MustGet(name string) *DocType {
	dt, ok := r.Get(name)
	if !ok {
		panic("unknown doctype " + name)
	}
	return dt
}

// All returns every doctype sorted by name.
func (r *Registry) All() []*DocType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*DocType, 0, len(r.types))
	for _, dt := range r.types {
		out = append(out, dt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LinksTo lists (doctype, fieldname) pairs whose Link field points at target.
func (r *Registry) LinksTo(target string) [][2]string {
	var out [][2]string
	for _, dt := range r.All() {
		for _, f := range dt.Fields {
			if f.Fieldtype == "Link" && f.Options == target {
				out = append(out, [2]string{dt.Name, f.Fieldname})
			}
		}
	}
	return out
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// TableName maps a doctype name to its table name.
func TableName(doctype string) string {
	return strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(doctype), "_"), "_")
}

// ColumnType maps a Frappe fieldtype to a Postgres type.
func ColumnType(fieldtype string) (string, bool) {
	switch fieldtype {
	case "Check":
		return "smallint", true
	case "Int":
		return "bigint", true
	case "Float", "Percent", "Rating", "Duration":
		return "double precision", true
	case "Currency":
		return "numeric(21,9)", true
	case "Date":
		return "date", true
	case "Datetime":
		return "timestamp(6)", true
	case "Time":
		return "time(6)", true
	case "JSON":
		return "jsonb", true
	case "Data", "Link", "Select", "Small Text", "Text", "Long Text", "Text Editor",
		"Markdown Editor", "HTML Editor", "Code", "Attach", "Attach Image", "Color",
		"Dynamic Link", "Password", "Read Only", "Signature", "Barcode", "Geolocation",
		"Phone", "Autocomplete", "Icon":
		return "text", true
	}
	return "", false
}
