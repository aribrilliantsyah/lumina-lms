// Package schema loads DocType metadata from JSON and syncs it to Postgres.
package schema

import (
	"encoding/json"
	"strconv"
	"strings"
)

// IntBool decodes Frappe's 0/1 ints (and bools/strings) into bool.
type IntBool bool

func (b *IntBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), `"`)
	switch s {
	case "1", "true":
		*b = true
	default:
		*b = false
	}
	return nil
}

// Field is one DocField.
type Field struct {
	Fieldname   string  `json:"fieldname"`
	Fieldtype   string  `json:"fieldtype"`
	Label       string  `json:"label"`
	Options     string  `json:"options"`
	Default     any     `json:"default"`
	Reqd        IntBool `json:"reqd"`
	Unique      IntBool `json:"unique"`
	Hidden      IntBool `json:"hidden"`
	ReadOnly    IntBool `json:"read_only"`
	Permlevel   int     `json:"permlevel"`
	FetchFrom   string  `json:"fetch_from"`
	SetOnlyOnce IntBool `json:"set_only_once"`
	SearchIndex IntBool `json:"search_index"`
}

// DefaultString returns the default as a string ("" when unset).
func (f Field) DefaultString() string {
	switch v := f.Default.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "1"
		}
		return "0"
	}
	b, _ := json.Marshal(f.Default)
	return string(b)
}

// DocPerm is one permission rule.
type DocPerm struct {
	Role      string  `json:"role"`
	Permlevel int     `json:"permlevel"`
	IfOwner   IntBool `json:"if_owner"`
	Read      IntBool `json:"read"`
	Write     IntBool `json:"write"`
	Create    IntBool `json:"create"`
	Delete    IntBool `json:"delete"`
	Submit    IntBool `json:"submit"`
	Cancel    IntBool `json:"cancel"`
	Amend     IntBool `json:"amend"`
	Share     IntBool `json:"share"`
	Report    IntBool `json:"report"`
	Export    IntBool `json:"export"`
	Import    IntBool `json:"import"`
	Print     IntBool `json:"print"`
	Email     IntBool `json:"email"`
	Select    IntBool `json:"select"`
}

// Has reports whether the rule grants ptype.
func (p DocPerm) Has(ptype string) bool {
	switch ptype {
	case "read":
		return bool(p.Read)
	case "write":
		return bool(p.Write)
	case "create":
		return bool(p.Create)
	case "delete":
		return bool(p.Delete)
	case "submit":
		return bool(p.Submit)
	case "cancel":
		return bool(p.Cancel)
	case "amend":
		return bool(p.Amend)
	case "share":
		return bool(p.Share)
	case "report":
		return bool(p.Report)
	case "export":
		return bool(p.Export)
	case "import":
		return bool(p.Import)
	case "print":
		return bool(p.Print)
	case "email":
		return bool(p.Email)
	case "select":
		return bool(p.Select)
	}
	return false
}

// DocType is the metadata of one document type.
type DocType struct {
	Name                 string    `json:"name"`
	Module               string    `json:"module"`
	Autoname             string    `json:"autoname"`
	NamingRule           string    `json:"naming_rule"`
	TitleField           string    `json:"title_field"`
	SearchFields         string    `json:"search_fields"`
	SortField            string    `json:"sort_field"`
	SortOrder            string    `json:"sort_order"`
	IsTable              IntBool   `json:"istable"`
	IsSingle             IntBool   `json:"issingle"`
	IsSubmittable        IntBool   `json:"is_submittable"`
	AllowRename          IntBool   `json:"allow_rename"`
	ShowTitleFieldInLink IntBool   `json:"show_title_field_in_link"`
	Fields               []Field   `json:"fields"`
	Permissions          []DocPerm `json:"permissions"`

	byName map[string]int
}

func (d *DocType) index() {
	d.byName = make(map[string]int, len(d.Fields))
	for i, f := range d.Fields {
		d.byName[f.Fieldname] = i
	}
}

// Field looks up a field by name.
func (d *DocType) Field(name string) (Field, bool) {
	if d.byName == nil {
		d.index()
	}
	i, ok := d.byName[name]
	if !ok {
		return Field{}, false
	}
	return d.Fields[i], true
}

// DataFields returns fields that are stored in a column.
func (d *DocType) DataFields() []Field {
	out := make([]Field, 0, len(d.Fields))
	for _, f := range d.Fields {
		if _, ok := ColumnType(f.Fieldtype); ok && f.Fieldname != "" {
			out = append(out, f)
		}
	}
	return out
}

// TableFields returns child-table fields.
func (d *DocType) TableFields() []Field {
	var out []Field
	for _, f := range d.Fields {
		if IsTableType(f.Fieldtype) {
			out = append(out, f)
		}
	}
	return out
}

// IsTableType reports whether a fieldtype holds child rows.
func IsTableType(ft string) bool { return ft == "Table" || ft == "Table MultiSelect" }

// StandardFieldNames are columns every table has.
var StandardFieldNames = []string{"name", "owner", "creation", "modified", "modified_by", "docstatus", "idx"}

// ChildFieldNames are the extra columns of child tables.
var ChildFieldNames = []string{"parent", "parenttype", "parentfield"}

// IsStandard reports whether name is a standard column of dt.
func (d *DocType) IsStandard(name string) bool {
	for _, s := range StandardFieldNames {
		if s == name {
			return true
		}
	}
	for _, s := range ChildFieldNames {
		if s == name {
			return true
		}
	}
	return false
}

// HasColumn reports whether name is queryable on dt (standard or data field).
func (d *DocType) HasColumn(name string) bool {
	if d.IsStandard(name) {
		return true
	}
	f, ok := d.Field(name)
	if !ok {
		return false
	}
	_, has := ColumnType(f.Fieldtype)
	return has
}

// Table returns the Postgres table name.
func (d *DocType) Table() string { return TableName(d.Name) }

// FieldType returns the fieldtype of a column (standard columns included).
func (d *DocType) FieldType(name string) string {
	switch name {
	case "creation", "modified":
		return "Datetime"
	case "docstatus", "idx":
		return "Int"
	case "name", "owner", "modified_by", "parent", "parenttype", "parentfield":
		return "Data"
	}
	if f, ok := d.Field(name); ok {
		return f.Fieldtype
	}
	return ""
}
