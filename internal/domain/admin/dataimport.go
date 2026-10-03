package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// Port of frappe/core/doctype/data_import/data_import.py (+ importer/exporter),
// CSV and XLSX only.

var (
	runningMu sync.Mutex
	running   = map[string]bool{}
)

func registerDataImport(p *platform.Platform, f *files.Files) {
	p.Hooks.On("Data Import", hooks.Validate, func(hc *hooks.Ctx) error { return validateDataImport(p, f, hc) })
	p.Hooks.On("Data Import", hooks.OnTrash, func(hc *hooks.Ctx) error {
		_, err := hc.Tx.Exec(hc.Ctx, `DELETE FROM data_import_log WHERE data_import = $1`, hc.Doc.Name())
		return err
	})

	r := p.Methods
	r.Add("frappe.core.doctype.data_import.data_import.get_preview_from_template", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		di, err := p.Model.Get(ctx, "Data Import", a.String("data_import"))
		if err != nil {
			return nil, err
		}
		fileURL, sheet := a.String("import_file"), a.String("google_sheets_url")
		if fileURL == "" && sheet == "" {
			fileURL, sheet = di.Str("import_file"), di.Str("google_sheets_url")
		}
		if fileURL == "" && sheet == "" {
			return nil, compat.Validation("Please set the import file or a Google Sheets URL first")
		}
		if fileURL != "" && !f.CanRead(ctx, common.Actor(c), fileURL) {
			return nil, compat.Permission("No permission to read %s", fileURL)
		}
		table, err := loadImportTable(ctx, f, fileURL, sheet)
		if err != nil {
			return nil, err
		}
		imp, err := parseImportFile(p, di.Str("reference_doctype"), table, columnToFieldMap(di.Str("template_options")))
		if err != nil {
			return nil, err
		}
		out := imp.preview(ctx, p)
		out["import_log"] = importLogs(ctx, p, di.Name(), []string{"row_indexes", "success"})
		return out, nil
	})
	r.Add("frappe.core.doctype.data_import.data_import.form_start_import", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		di, err := p.Model.Get(ctx, "Data Import", a.String("data_import"))
		if err != nil {
			return nil, err
		}
		if !p.Perm.Can(ctx, common.Actor(c), "Data Import", perm.Write, di) {
			return nil, compat.Permission("No permission for Data Import")
		}
		name := di.Name()
		runningMu.Lock()
		if running[name] {
			runningMu.Unlock()
			return false, nil
		}
		running[name] = true
		runningMu.Unlock()
		act := common.Actor(c)
		p.Jobs.Enqueue("data_import::"+name, func(jctx context.Context) error {
			defer func() {
				runningMu.Lock()
				delete(running, name)
				runningMu.Unlock()
			}()
			return runImport(actor.With(jctx, act), p, f, name)
		})
		return true, nil
	})
	r.Add("frappe.core.doctype.data_import.data_import.get_import_logs", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		di, err := p.Model.Get(ctx, "Data Import", a.String("data_import"))
		if err != nil {
			return nil, err
		}
		return importLogs(ctx, p, di.Name(), []string{"success", "docname", "messages", "exception", "row_indexes"}), nil
	})
	r.Register(compat.Method{Name: "frappe.core.doctype.data_import.data_import.download_template", Raw: true,
		Handler: func(c *echo.Context, a compat.Args) (any, error) { return nil, downloadTemplate(c, p, a) }})
}

func importLogs(ctx context.Context, p *platform.Platform, dataImport string, fields []string) []document.Doc {
	rows, _ := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Data Import Log", Fields: fields,
		Filters: store.Eq(map[string]any{"data_import": dataImport}), OrderBy: "log_index asc", Limit: 5000})
	if rows == nil {
		return []document.Doc{}
	}
	return rows
}

func importableDoctype(p *platform.Platform, doctype string) (*schema.DocType, error) {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil, compat.Validation("DocType %s not found", doctype)
	}
	if dt.IsTable || dt.IsSingle {
		return nil, compat.Validation("Cannot import %s", doctype)
	}
	return dt, nil
}

// validateDataImport ports DataImport.validate.
func validateDataImport(p *platform.Platform, f *files.Files, hc *hooks.Ctx) error {
	d := hc.Doc
	if hc.Old != nil && hc.Old.Str("reference_doctype") != "" {
		d["reference_doctype"] = hc.Old.Str("reference_doctype")
	}
	doctype := d.Str("reference_doctype")
	if _, err := importableDoctype(p, doctype); err != nil {
		return err
	}
	if !p.Perm.CanDoctype(hc.Actor, doctype, perm.Create) && !p.Perm.CanDoctype(hc.Actor, doctype, perm.Write) {
		return compat.Permission("You are not permitted to import %s", doctype)
	}
	if d.Str("import_type") == "" {
		d["import_type"] = "Insert New Records"
	}
	if d.Str("status") == "" {
		d["status"] = "Pending"
	}
	if u := d.Str("google_sheets_url"); u != "" && !strings.Contains(u, "docs.google.com/spreadsheets") {
		return compat.Validation("'%s' is not a valid Google Sheets URL", u)
	}
	fileURL := d.Str("import_file")
	changed := hc.Old == nil || hc.Old.Str("import_file") != fileURL
	if fileURL == "" || !changed {
		return nil
	}
	if !f.CanRead(hc.Ctx, hc.Actor, fileURL) {
		return compat.Permission("No permission to read %s", fileURL)
	}
	table, err := loadImportTable(hc.Ctx, f, fileURL, "")
	if err != nil {
		return err
	}
	imp, err := parseImportFile(p, doctype, table, columnToFieldMap(d.Str("template_options")))
	if err != nil {
		return err
	}
	d["payload_count"] = len(imp.payloads(hc.Ctx, p))
	b, _ := json.Marshal(imp.warnings(hc.Ctx, p))
	d["template_warnings"] = string(b)
	return nil
}

// runImport ports data_import.start_import / Importer.import_data.
func runImport(ctx context.Context, p *platform.Platform, f *files.Files, name string) error {
	defer p.RT.PublishUser(actor.From(ctx).User, "data_import_refresh", map[string]any{"data_import": name})
	sudo := model.Sudo(ctx)
	di, err := p.Store.Get(ctx, p.Model.DB(ctx), "Data Import", name)
	if err != nil {
		return err
	}
	setStatus := func(status string) error {
		return p.Store.SetValue(ctx, p.Model.DB(ctx), "Data Import", name, document.Doc{"status": status})
	}
	table, err := loadImportTable(ctx, f, di.Str("import_file"), di.Str("google_sheets_url"))
	var imp *importFile
	if err == nil {
		imp, err = parseImportFile(p, di.Str("reference_doctype"), table, columnToFieldMap(di.Str("template_options")))
	}
	if err != nil {
		_ = setStatus("Error")
		return err
	}
	logs := importLogs(ctx, p, name, []string{"row_indexes", "success", "log_index"})
	logIndex := 0
	imported := map[int]bool{}
	if len(logs) > 0 && di.Str("status") != "Pending" {
		logIndex = int(logs[len(logs)-1].Int("log_index")) + 1
		for _, l := range logs {
			if l.Bool("success") {
				var idx []int
				_ = json.Unmarshal([]byte(l.Str("row_indexes")), &idx)
				for _, i := range idx {
					imported[i] = true
				}
			}
		}
		if _, err := p.Model.DB(ctx).Exec(ctx, `DELETE FROM data_import_log WHERE data_import = $1 AND success = 0`, name); err != nil {
			return err
		}
	}
	payloads := imp.payloads(ctx, p)
	user := actor.From(ctx).User
	for i, pl := range payloads {
		if slices.ContainsFunc(pl.Rows, func(r int) bool { return imported[r] }) {
			continue
		}
		log := document.Doc{"doctype": "Data Import Log", "data_import": name, "log_index": logIndex}
		rows, _ := json.Marshal(pl.Rows)
		log["row_indexes"] = string(rows)
		doc, ierr := importDoc(ctx, p, di.Str("import_type"), pl.Doc)
		if ierr == nil {
			log["success"], log["docname"], log["messages"] = 1, doc.Name(), "[]"
		} else {
			msgs, _ := json.Marshal([]map[string]any{{"message": ierr.Error(), "indicator": "red", "raise_exception": 1}})
			log["success"], log["messages"], log["exception"] = 0, string(msgs), ierr.Error()
		}
		if _, err := p.Model.Insert(sudo, log); err != nil {
			return err
		}
		logIndex++
		p.RT.PublishUser(user, "data_import_progress", map[string]any{"current": i + 1, "total": len(payloads),
			"docname": log["docname"], "data_import": name, "success": log["success"] == 1})
	}
	var ok, failed int64
	_ = p.Model.DB(ctx).QueryRow(ctx, `SELECT count(*) FILTER (WHERE success = 1), count(*) FILTER (WHERE success = 0)
		FROM data_import_log WHERE data_import = $1`, name).Scan(&ok, &failed)
	switch {
	case failed == 0:
		return setStatus("Success")
	case ok == 0:
		return setStatus("Error")
	}
	return setStatus("Partial Success")
}

func importDoc(ctx context.Context, p *platform.Platform, importType string, d document.Doc) (document.Doc, error) {
	if err := validateLinks(ctx, p, d.Doctype(), d); err != nil {
		return nil, err
	}
	if importType == "Update Existing Records" {
		name := d.Str("name")
		if name == "" {
			return nil, compat.Validation("ID is required to update existing records")
		}
		vals := d.Clone()
		delete(vals, "name")
		delete(vals, "doctype")
		return p.Model.Update(ctx, d.Doctype(), name, vals)
	}
	return p.Model.Insert(ctx, d)
}

// downloadTemplate ports data_import.download_template / Exporter.build_response.
func downloadTemplate(c *echo.Context, p *platform.Platform, a compat.Args) error {
	ctx := common.Ctx(c)
	act := common.Actor(c)
	doctype := a.String("doctype")
	dt, err := importableDoctype(p, doctype)
	if err != nil {
		return err
	}
	if !p.Perm.CanDoctype(act, doctype, perm.Export) {
		return compat.Permission("You are not allowed to export %s doctype", doctype)
	}
	var exportFields map[string][]string
	if a.Has("export_fields") && a.String("export_fields") != "" {
		if err := a.JSON("export_fields", &exportFields); err != nil {
			return compat.Validation("Invalid export_fields")
		}
	}
	cols := exportColumns(p, dt, exportFields)
	header := make([]string, len(cols))
	for i, c := range cols {
		header[i] = c.header
	}
	rows := [][]string{header}
	records := a.String("export_records")
	if records != "" && records != "blank_template" {
		limit := 0
		if records == "5_records" {
			limit = 5
		}
		data, err := exportRows(ctx, p, dt, cols, limit)
		if err != nil {
			return err
		}
		rows = append(rows, data...)
	}
	fileType := a.String("file_type")
	if fileType == "Excel" {
		b, err := writeXLSX(doctype, rows)
		if err != nil {
			return err
		}
		setAttachment(c, doctype+".xlsx")
		return c.Blob(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", b)
	}
	setAttachment(c, doctype+".csv")
	return c.Blob(http.StatusOK, "text/csv; charset=utf-8", writeCSV(rows))
}

func setAttachment(c *echo.Context, filename string) {
	c.Response().Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
		strings.ReplaceAll(filename, `"`, ""), url.PathEscape(filename)))
}

type exportColumn struct {
	header     string
	tableField string // "" for parent fields
	fieldname  string
}

// exportColumns ports Exporter.get_all_exportable_fields / get_header.
func exportColumns(p *platform.Platform, dt *schema.DocType, selected map[string][]string) []exportColumn {
	pick := func(key string, all []string) []string {
		if selected == nil {
			return all
		}
		var out []string
		for _, f := range selected[key] {
			if slices.Contains(all, f) {
				out = append(out, f)
			}
		}
		return out
	}
	fieldsOf := func(d *schema.DocType) ([]string, map[string]string) {
		names := []string{"name"}
		labels := map[string]string{"name": "ID"}
		for _, f := range d.Fields {
			if exportable(f) {
				names = append(names, f.Fieldname)
				labels[f.Fieldname] = f.Label
				if f.Label == "" {
					labels[f.Fieldname] = f.Fieldname
				}
			}
		}
		return names, labels
	}
	var cols []exportColumn
	names, labels := fieldsOf(dt)
	for _, n := range pick(dt.Name, names) {
		cols = append(cols, exportColumn{header: labels[n], fieldname: n})
	}
	for _, tf := range dt.TableFields() {
		cdt, ok := p.Reg.Get(tf.Options)
		if !ok {
			continue
		}
		if selected != nil && selected[tf.Fieldname] == nil {
			continue
		}
		tl := tf.Label
		if tl == "" {
			tl = tf.Fieldname
		}
		cn, cl := fieldsOf(cdt)
		for _, n := range pick(tf.Fieldname, cn) {
			cols = append(cols, exportColumn{header: cl[n] + " (" + tl + ")", tableField: tf.Fieldname, fieldname: n})
		}
	}
	return cols
}

// exportRows ports Exporter.get_data_to_export: one row per document plus a
// row for every extra child record.
func exportRows(ctx context.Context, p *platform.Platform, dt *schema.DocType, cols []exportColumn, limit int) ([][]string, error) {
	docs, err := p.Model.List(ctx, store.ListQuery{Doctype: dt.Name, Fields: []string{"name"}, OrderBy: "creation desc", Limit: limit})
	if err != nil {
		return nil, err
	}
	var out [][]string
	for _, ref := range docs {
		d, err := p.Model.Get(ctx, dt.Name, ref.Name())
		if err != nil {
			continue
		}
		height := 1
		for _, c := range cols {
			if c.tableField != "" {
				height = max(height, len(d.Children(c.tableField)))
			}
		}
		for i := 0; i < height; i++ {
			row := make([]string, len(cols))
			for j, c := range cols {
				switch {
				case c.tableField == "" && i == 0:
					row[j] = exportValue(d[c.fieldname])
				case c.tableField != "":
					if kids := d.Children(c.tableField); i < len(kids) {
						row[j] = exportValue(kids[i][c.fieldname])
					}
				}
			}
			out = append(out, row)
		}
	}
	return out, nil
}

func exportValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case compat.Date, compat.Datetime, compat.Time:
		b, _ := json.Marshal(x)
		return strings.Trim(string(b), `"`)
	}
	return document.ToString(v)
}

// validateLinks ports the LinkValidationError raised by doc.insert/save for
// imported values: every Link value (children included) must exist.
func validateLinks(ctx context.Context, p *platform.Platform, doctype string, d document.Doc) error {
	dt, ok := p.Reg.Get(doctype)
	if !ok {
		return nil
	}
	for _, f := range dt.Fields {
		if f.Fieldtype == "Link" && d.Str(f.Fieldname) != "" {
			if _, known := p.Reg.Get(f.Options); !known {
				continue
			}
			if ok, _ := p.Store.Exists(ctx, p.Model.DB(ctx), f.Options, d.Str(f.Fieldname)); !ok {
				return compat.Validation("Could not find %s: %s", f.Label, d.Str(f.Fieldname))
			}
		}
	}
	for _, tf := range dt.TableFields() {
		for _, kid := range d.Children(tf.Fieldname) {
			if err := validateLinks(ctx, p, tf.Options, kid); err != nil {
				return err
			}
		}
	}
	return nil
}
