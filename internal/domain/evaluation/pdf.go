package evaluation

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/files"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// defaultPrintFormat is the standard certificate Print Format (lms/lms/print_format/certificate).
const defaultPrintFormat = "Certificate"

// pdfTools are tried in order; the first one on PATH renders the PDF.
var pdfTools = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "wkhtmltopdf"}

func registerPDF(p *platform.Platform, f *files.Files) {
	p.Methods.Register(compat.Method{Name: "frappe.utils.print_format.download_pdf", Raw: true,
		Handler: func(c *echo.Context, a compat.Args) (any, error) { return nil, downloadPDF(c, p, f, a) }})
	if err := ensureCertificatePrintFormat(systemCtx(context.Background()), p); err != nil {
		p.Log.Warn("certificate print format not seeded", "err", err)
	}
}

// ensureCertificatePrintFormat installs the standard "Certificate" Print Format row.
func ensureCertificatePrintFormat(ctx context.Context, p *platform.Platform) error {
	if p.Pool == nil {
		return nil
	}
	if ok, err := p.Store.Exists(ctx, p.Model.DB(ctx), "Print Format", defaultPrintFormat); err != nil || ok {
		return err
	}
	_, err := p.Model.Insert(ctx, document.Doc{"doctype": "Print Format", "name": defaultPrintFormat, "doc_type": "LMS Certificate",
		"module": "LMS", "standard": "Yes", "custom_format": 1, "print_format_type": "Jinja"})
	if compat.IsExc(err, "DuplicateEntryError") {
		return nil
	}
	return err
}

func downloadPDF(c *echo.Context, p *platform.Platform, f *files.Files, a compat.Args) error {
	ctx := common.Ctx(c)
	doctype, name := a.String("doctype"), a.String("name")
	if doctype != "LMS Certificate" {
		return compat.Validation("No printable format for %s", doctype)
	}
	doc, err := p.Store.Get(ctx, p.Model.DB(ctx), doctype, name)
	if err != nil {
		return err
	}
	if !p.Perm.Can(ctx, actor.From(ctx), doctype, perm.Print, doc) {
		return compat.Permission("No permission for %s", doctype)
	}
	if handled, err := uploadedPDF(c, f, doc); handled {
		return err
	}
	html, err := certificateHTML(ctx, p, f, doc, a.String("format"))
	if err != nil {
		return err
	}
	pdf, err := htmlToPDF(ctx, html)
	if err != nil {
		return err
	}
	filename := strings.NewReplacer(" ", "-", "/", "-").Replace(name) + ".pdf"
	c.Response().Header().Set("Content-Disposition", `inline; filename="`+filename+`"`)
	return c.Blob(http.StatusOK, "application/pdf", pdf)
}

// certificateHTML renders the requested Print Format (the standard one when empty or "Certificate").
func certificateHTML(ctx context.Context, p *platform.Platform, f *files.Files, doc document.Doc, format string) (string, error) {
	css, err := templateFS.ReadFile("templates/certificate.css")
	if err != nil {
		return "", err
	}
	body, err := templateFS.ReadFile("templates/certificate.html")
	if err != nil {
		return "", err
	}
	if format != "" && format != defaultPrintFormat {
		pf, err := p.Store.Get(ctx, p.Model.DB(ctx), "Print Format", format)
		if err != nil {
			return "", err
		}
		if pf.Str("html") == "" {
			return "", compat.Validation("Print Format %s has no HTML template", format)
		}
		body, css = []byte(pf.Str("html")), []byte(pf.Str("css"))
	}
	tpl, err := pongo2.FromBytes(body)
	if err != nil {
		return "", compat.Validation("Print Format %s cannot be rendered: %v", format, err)
	}
	inner, err := tpl.Execute(certificateContext(ctx, p, f, doc))
	if err != nil {
		return "", compat.Validation("Print Format %s cannot be rendered: %v", format, err)
	}
	page, err := templateFS.ReadFile("templates/print_page.html")
	if err != nil {
		return "", err
	}
	ptpl, err := pongo2.FromBytes(page)
	if err != nil {
		return "", err
	}
	return ptpl.Execute(pongo2.Context{"title": doc.Name(), "css": string(css), "body": inner})
}

func certificateContext(ctx context.Context, p *platform.Platform, f *files.Files, doc document.Doc) pongo2.Context {
	q := p.Model.DB(ctx)
	fullName, _ := p.Store.Value(ctx, q, "User", doc.Str("member"), "full_name")
	course := map[string]any{}
	if rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course", Fields: []string{"title", "name", "image"},
		Filters: store.Eq(map[string]any{"name": doc.Str("course")})}); len(rows) > 0 {
		course = rows[0]
	}
	logo, _ := p.Store.SingleValue(ctx, q, "Website Settings", "banner_image")
	brand, _ := p.Store.SingleValue(ctx, q, "Website Settings", "app_name")
	var instructors []string
	if rows, err := q.Query(ctx, `SELECT coalesce(u.full_name, ci.instructor) FROM course_instructor ci
		LEFT JOIN "user" u ON u.name = ci.instructor WHERE ci.parent = $1 ORDER BY ci.idx`, doc.Str("course")); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				instructors = append(instructors, n)
			}
		}
		rows.Close()
	}
	issue := ""
	if d, ok := dateOf(doc["issue_date"]); ok {
		issue = formatMediumDate(d)
	}
	return pongo2.Context{"doc": map[string]any(doc), "member": map[string]any{"full_name": document.ToString(fullName)},
		"course": course, "logo": localAsset(f, document.ToString(logo)), "brand_name": document.ToString(brand),
		"instructors": instructors, "issue_date": issue}
}

// localAsset turns a site file URL into a file:// URL the headless renderer can load.
func localAsset(f *files.Files, u string) string {
	if f == nil || u == "" {
		return u
	}
	if p := f.PathFor(u); p != "" {
		return (&url.URL{Scheme: "file", Path: p}).String()
	}
	return u
}

func findPDFTool() (string, string) {
	for _, t := range pdfTools {
		if path, err := exec.LookPath(t); err == nil {
			return t, path
		}
	}
	return "", ""
}

// htmlToPDF shells out to headless Chromium/Chrome or wkhtmltopdf.
func htmlToPDF(ctx context.Context, html string) ([]byte, error) {
	tool, bin := findPDFTool()
	if bin == "" {
		return nil, compat.Validation("PDF generation needs chromium, google-chrome or wkhtmltopdf on PATH; none was found.")
	}
	dir, err := os.MkdirTemp("", "lms-pdf-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "page.html"), filepath.Join(dir, "page.pdf")
	if err := os.WriteFile(in, []byte(html), 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if tool == "wkhtmltopdf" {
		cmd = exec.CommandContext(ctx, bin, "--quiet", "--enable-local-file-access", "-O", "Landscape", in, out)
	} else {
		cmd = exec.CommandContext(ctx, bin, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
			"--user-data-dir="+filepath.Join(dir, "profile"), "--no-pdf-header-footer", "--print-to-pdf-no-header",
			"--print-to-pdf="+out, (&url.URL{Scheme: "file", Path: in}).String())
	}
	msg, runErr := cmd.CombinedOutput()
	pdf, err := os.ReadFile(out)
	if err != nil || len(pdf) == 0 {
		return nil, compat.Validation("PDF generation with %s failed: %v %s", tool, runErr, strings.TrimSpace(string(msg)))
	}
	return pdf, nil
}
