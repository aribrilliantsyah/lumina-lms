package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/platform"
	"lms/internal/schema"
)

// Port of frappe.core.doctype.data_import.importer (ImportFile/Header/Column/Row).

// maxRowsInPreview mirrors importer.MAX_ROWS_IN_PREVIEW.
const maxRowsInPreview = 10

// noValueFieldtypes are skipped by import and export (display + no_value fields).
var noValueFieldtypes = []string{"Section Break", "Column Break", "Tab Break", "HTML", "Table", "Table MultiSelect",
	"Button", "Image", "Fold", "Heading"}

// importField is a resolved column target.
type importField struct {
	Fieldname  string
	Fieldtype  string
	Label      string
	Options    string
	Reqd       int
	Default    any
	ReadOnly   int
	Parent     string // doctype the field belongs to
	TableField string // child table fieldname on the parent; "" for parent fields
	TableLabel string
}

func (f *importField) dfDict() map[string]any {
	var def any
	if f.Default != nil && document.ToString(f.Default) != "" {
		def = f.Default
	}
	return map[string]any{"fieldtype": f.Fieldtype, "fieldname": f.Fieldname, "label": f.Label, "options": nilIfEmpty(f.Options),
		"parent": f.Parent, "reqd": f.Reqd, "default": def, "read_only": f.ReadOnly}
}

func nameField(doctype string) *importField {
	return &importField{Fieldname: "name", Fieldtype: "Data", Label: "ID", Reqd: 1, Parent: doctype}
}

func exportable(f schema.Field) bool {
	if f.Fieldname == "" {
		return false
	}
	_, stored := schema.ColumnType(f.Fieldtype)
	return stored && !slices.Contains(noValueFieldtypes, f.Fieldtype)
}

func toImportField(f schema.Field, parent string) *importField {
	return &importField{Fieldname: f.Fieldname, Fieldtype: f.Fieldtype, Label: f.Label, Options: f.Options,
		Reqd: b2i(bool(f.Reqd)), Default: f.Default, ReadOnly: b2i(bool(f.ReadOnly)), Parent: parent}
}

// headerMap ports get_df_for_column_header's lookup table.
func headerMap(p *platform.Platform, doctype string) map[string]*importField {
	out := map[string]*importField{}
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return out
	}
	id := nameField(doctype)
	out["ID"], out["name"] = id, id
	for _, f := range dt.Fields {
		if !exportable(f) {
			continue
		}
		df := toImportField(f, doctype)
		if f.Label != "" {
			if _, taken := out[f.Label]; !taken {
				out[f.Label] = df
			}
		}
		out[f.Fieldname] = df
	}
	for _, tf := range dt.TableFields() {
		cdt, ok := p.Reg.Get(tf.Options)
		if !ok {
			continue
		}
		tl := tf.Label
		if tl == "" {
			tl = tf.Fieldname
		}
		cid := nameField(cdt.Name)
		cid.TableField, cid.TableLabel = tf.Fieldname, tl
		out["ID ("+tl+")"], out[tf.Fieldname+".name"] = cid, cid
		for _, f := range cdt.Fields {
			if !exportable(f) {
				continue
			}
			df := toImportField(f, cdt.Name)
			df.TableField, df.TableLabel = tf.Fieldname, tl
			out[f.Label+" ("+tl+")"] = df
			out[tf.Fieldname+"."+f.Fieldname] = df
		}
	}
	return out
}

// childFieldByName resolves a bare child fieldname (how the SPA's mapping
// combobox names child columns) when the parent has no field of that name.
func childFieldByName(m map[string]*importField, fieldname string) *importField {
	for k, df := range m {
		if df.TableField != "" && strings.HasSuffix(k, "."+fieldname) && df.Fieldname == fieldname {
			return df
		}
	}
	return nil
}

type importColumn struct {
	Index      int
	Header     string
	MapToField string
	DF         *importField
	Skip       bool
	Warnings   []map[string]any
}

func (c *importColumn) asDict(doctype string) map[string]any {
	d := map[string]any{"index": c.Index, "column_number": c.Index + 1, "doctype": doctype, "header_title": c.Header,
		"map_to_field": nilIfEmpty(c.MapToField), "date_format": nil, "df": nil, "skip_import": c.Skip, "warnings": c.Warnings}
	if c.DF != nil {
		d["df"] = c.DF.dfDict()
		d["is_child_table_field"] = c.DF.TableField != ""
	}
	if c.Warnings == nil {
		d["warnings"] = []any{}
	}
	return d
}

// importFile is a parsed template ready for preview or import.
type importFile struct {
	Doctype string
	Columns []*importColumn
	Rows    [][]string // data rows (header excluded)
}

// rowNumber is the 1-based file row of data row i (the header is row 1).
func rowNumber(i int) int { return i + 2 }

func parseImportFile(p *platform.Platform, doctype string, table [][]string, columnToField map[string]string) (*importFile, error) {
	if len(table) == 0 {
		return nil, compat.Validation("Import template should contain a Header and atleast one row.")
	}
	m := headerMap(p, doctype)
	header := table[0]
	f := &importFile{Doctype: doctype, Rows: table[1:]}
	seen := map[string]bool{}
	for j, h := range header {
		h = strings.TrimSpace(h)
		col := &importColumn{Index: j, Header: h, MapToField: columnToField[fmt.Sprint(j)]}
		switch {
		case h != "" && seen[h]:
			col.Skip = true
			col.Warnings = append(col.Warnings, map[string]any{"col": j + 1, "message": fmt.Sprintf("Skipping Duplicate Column %s", bold(h)), "type": "info"})
		case col.MapToField == "Don't Import":
			col.Skip = true
			col.Warnings = append(col.Warnings, map[string]any{"col": j + 1, "message": fmt.Sprintf("Skipping column %s", bold(h)), "type": "info"})
		case col.MapToField != "":
			col.DF = m[col.MapToField]
			if col.DF == nil {
				col.DF = childFieldByName(m, col.MapToField)
			}
			if col.DF != nil {
				title := h
				if title == "" {
					title = "<i>Untitled Column</i>"
				}
				col.Warnings = append(col.Warnings, map[string]any{"col": j + 1,
					"message": fmt.Sprintf("Mapping column %s to field %s", bold(title), bold(col.DF.Label)), "type": "info"})
			}
		case h != "":
			col.DF = m[h]
		}
		if h != "" {
			seen[h] = true
		}
		if col.DF == nil && !col.Skip {
			col.Skip = true
			col.Warnings = append(col.Warnings, map[string]any{"col": j + 1, "message": fmt.Sprintf("Cannot match column %s with any field", bold(h)), "type": "info"})
		}
		f.Columns = append(f.Columns, col)
	}
	return f, nil
}

func cell(row []string, i int) string {
	if i < len(row) {
		return strings.TrimSpace(row[i])
	}
	return ""
}

// valueWarnings ports Column.validate_values for Link and Select columns.
func (f *importFile) valueWarnings(ctx context.Context, p *platform.Platform) []map[string]any {
	var out []map[string]any
	for _, c := range f.Columns {
		if c.Skip || c.DF == nil {
			continue
		}
		var values []string
		for _, r := range f.Rows {
			if v := cell(r, c.Index); v != "" && !slices.Contains(values, v) {
				values = append(values, v)
			}
		}
		switch c.DF.Fieldtype {
		case "Link":
			if _, ok := p.Reg.Get(c.DF.Options); !ok {
				continue
			}
			var missing []string
			for _, v := range values {
				if ok, _ := p.Store.Exists(ctx, p.Model.DB(ctx), c.DF.Options, v); !ok {
					missing = append(missing, v)
				}
			}
			if len(missing) > 0 {
				out = append(out, map[string]any{"col": c.Index + 1, "type": "warning",
					"message": fmt.Sprintf("The following values do not exist for %s: %s", c.DF.Options, strings.Join(missing, ", "))})
			}
		case "Select":
			opts := strings.Split(c.DF.Options, "\n")
			var invalid []string
			for _, v := range values {
				if !slices.Contains(opts, v) {
					invalid = append(invalid, v)
				}
			}
			if len(invalid) > 0 {
				var shown []string
				for _, o := range opts {
					if o != "" {
						shown = append(shown, o)
					}
				}
				out = append(out, map[string]any{"col": c.Index + 1, "type": "warning",
					"message": fmt.Sprintf("The following values are invalid: %s. Values must be one of %s", bold(strings.Join(invalid, ", ")), bold(strings.Join(shown, ", ")))})
			}
		}
	}
	return out
}

func (f *importFile) warnings(ctx context.Context, p *platform.Platform) []map[string]any {
	out := []map[string]any{}
	for _, c := range f.Columns {
		out = append(out, c.Warnings...)
	}
	return append(out, f.valueWarnings(ctx, p)...)
}

// preview ports ImportFile.get_data_for_import_preview.
func (f *importFile) preview(ctx context.Context, p *platform.Platform) map[string]any {
	cols := []map[string]any{{"header_title": "Sr. No", "skip_import": true}}
	for _, c := range f.Columns {
		cols = append(cols, c.asDict(f.Doctype))
	}
	data := make([][]any, 0, len(f.Rows))
	for i, r := range f.Rows {
		row := []any{rowNumber(i)}
		for j := range f.Columns {
			row = append(row, cell(r, j))
		}
		data = append(data, row)
	}
	out := map[string]any{"columns": cols, "warnings": f.warnings(ctx, p)}
	if len(data) > maxRowsInPreview {
		out["max_rows_exceeded"] = true
		out["max_rows_in_preview"] = maxRowsInPreview
		out["total_number_of_rows"] = len(data)
		data = data[:maxRowsInPreview]
	}
	out["data"] = data
	return out
}

// payload is one document built from one or more consecutive rows.
type payload struct {
	Doc  document.Doc
	Rows []int // row numbers
}

// payloads ports ImportFile.get_payloads_for_import: a row with any parent
// value starts a new document; child values append a child row.
func (f *importFile) payloads(ctx context.Context, p *platform.Platform) []payload {
	var out []payload
	for i, r := range f.Rows {
		parentVals := document.Doc{}
		childVals := map[string]document.Doc{}
		for _, c := range f.Columns {
			if c.Skip || c.DF == nil {
				continue
			}
			v := cell(r, c.Index)
			if v == "" {
				continue
			}
			val := parseValue(ctx, p, c.DF, v)
			if c.DF.TableField == "" {
				parentVals[c.DF.Fieldname] = val
			} else {
				if childVals[c.DF.TableField] == nil {
					childVals[c.DF.TableField] = document.Doc{}
				}
				childVals[c.DF.TableField][c.DF.Fieldname] = val
			}
		}
		if len(parentVals) > 0 || len(out) == 0 {
			parentVals["doctype"] = f.Doctype
			out = append(out, payload{Doc: parentVals})
		}
		cur := &out[len(out)-1]
		cur.Rows = append(cur.Rows, rowNumber(i))
		for _, tf := range tableFieldOrder(p, f.Doctype) {
			if kid := childVals[tf]; kid != nil {
				cur.Doc[tf] = append(document.ToDocs(cur.Doc[tf]), kid)
			}
		}
	}
	return out
}

func tableFieldOrder(p *platform.Platform, doctype string) []string {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil
	}
	var out []string
	for _, tf := range dt.TableFields() {
		out = append(out, tf.Fieldname)
	}
	return out
}

var dateFormats = map[string]string{
	"dd-mm-yyyy": "02-01-2006", "mm-dd-yyyy": "01-02-2006", "yyyy-mm-dd": "2006-01-02",
	"dd/mm/yyyy": "02/01/2006", "mm/dd/yyyy": "01/02/2006", "dd.mm.yyyy": "02.01.2006",
}

// parseValue ports Row.parse_value: checks, numbers and dates in the site's format.
func parseValue(ctx context.Context, p *platform.Platform, df *importField, v string) any {
	switch df.Fieldtype {
	case "Check":
		switch strings.ToLower(v) {
		case "1", "yes", "true", "y":
			return 1
		}
		return 0
	case "Int":
		return document.ToInt(v)
	case "Float", "Currency", "Percent":
		return document.ToFloat(strings.ReplaceAll(v, ",", ""))
	case "Date", "Datetime":
		if _, err := compat.ParseDatetime(v); err == nil {
			return v
		}
		ss, _ := p.Store.GetSingle(ctx, p.Model.DB(ctx), "System Settings")
		if layout, ok := dateFormats[ss.Str("date_format")]; ok {
			parts := strings.SplitN(v, " ", 2)
			if t, err := time.Parse(layout, parts[0]); err == nil {
				s := t.Format("2006-01-02")
				if len(parts) == 2 && df.Fieldtype == "Datetime" {
					s += " " + parts[1]
				}
				return s
			}
		}
	}
	return v
}

var sheetIDRe = regexp.MustCompile(`docs\.google\.com/spreadsheets/d/([^/]+)`)
var sheetGIDRe = regexp.MustCompile(`gid=(\d+)`)

// googleSheetsCSV ports frappe.utils.csvutils.get_csv_content_from_google_sheets.
func googleSheetsCSV(ctx context.Context, sheetURL string) ([]byte, error) {
	m := sheetIDRe.FindStringSubmatch(sheetURL)
	if m == nil {
		return nil, compat.Validation("'%s' is not a valid Google Sheets URL", sheetURL)
	}
	export := "https://docs.google.com/spreadsheets/d/" + m[1] + "/export?format=csv"
	if g := sheetGIDRe.FindStringSubmatch(sheetURL); g != nil {
		export += "&gid=" + g[1]
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, export, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, compat.Validation("Could not fetch Google Sheet: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode != http.StatusOK || strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		return nil, compat.Validation("Google Sheets URL must end with \"gid={number}\". Copy and paste the URL from the browser address bar and try again.")
	}
	return body, nil
}

// loadImportTable reads the template behind a Data Import (file or sheet).
func loadImportTable(ctx context.Context, f *files.Files, importFileURL, sheetURL string) ([][]string, error) {
	if importFileURL != "" {
		path := f.PathFor(importFileURL)
		if path == "" {
			return nil, compat.Validation("Invalid import file %s", importFileURL)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, compat.NotFound("File %s not found", importFileURL)
		}
		t, err := readTable(path, b)
		if err != nil {
			return nil, compat.Validation("%s", err.Error())
		}
		return t, nil
	}
	b, err := googleSheetsCSV(ctx, sheetURL)
	if err != nil {
		return nil, err
	}
	t, err := readTable("sheet.csv", b)
	if err != nil {
		return nil, compat.Validation("%s", err.Error())
	}
	return t, nil
}

// columnToFieldMap reads template_options.column_to_field_map.
func columnToFieldMap(templateOptions string) map[string]string {
	out := map[string]string{}
	if templateOptions == "" {
		return out
	}
	var opts struct {
		Map map[string]any `json:"column_to_field_map"`
	}
	if json.Unmarshal([]byte(templateOptions), &opts) == nil {
		for k, v := range opts.Map {
			out[k] = document.ToString(v)
		}
	}
	return out
}
