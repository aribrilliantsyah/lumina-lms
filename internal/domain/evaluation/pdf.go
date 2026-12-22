package evaluation

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v5"
	"github.com/skip2/go-qrcode"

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
var pdfTools = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "msedge", "wkhtmltopdf"}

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
	verifyURL := certificateVerifyURL(c, p, doc)
	html, err := certificateHTML(ctx, p, f, doc, a.String("format"), verifyURL)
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

func certificateVerifyURL(c *echo.Context, p *platform.Platform, doc document.Doc) string {
	num := strings.TrimSpace(doc.Str("certificate_number"))
	if num == "" {
		num = doc.Name()
	}
	if num == "" {
		return ""
	}
	base := ""
	if c != nil && c.Request() != nil && c.Request().Host != "" {
		scheme := c.Scheme()
		if scheme == "" {
			scheme = "https"
		}
		base = scheme + "://" + c.Request().Host
	} else if p != nil && p.Cfg.SiteName != "" {
		base = "https://" + p.Cfg.SiteName
	}
	return base + "/verify?number=" + url.QueryEscape(num)
}

func resolveEffectiveCertificateDesign(ctx context.Context, p *platform.Platform, doc document.Doc) (CertificateDesign, bool) {
	var q store.DB
	if p != nil && p.Pool != nil {
		q = p.Model.DB(ctx)
	}
	if raw, checkEnabled := resolveCertificateDesignRaw(ctx, p, q, doc); raw != "" {
		if d, err := parseCertificateDesign(raw); err == nil && (!checkEnabled || d.enabled()) {
			return d, true
		}
	}
	d, _ := parseCertificateDesign("")
	return d, false
}

// certificateHTML renders the requested Print Format (the standard one when empty or "Certificate").
func certificateHTML(ctx context.Context, p *platform.Platform, f *files.Files, doc document.Doc, format string, verifyURL string) (string, error) {
	css, err := templateFS.ReadFile("templates/certificate.css")
	if err != nil {
		return "", err
	}
	body, err := templateFS.ReadFile("templates/certificate.html")
	if err != nil {
		return "", err
	}
	if format == "" {
		format = doc.Str("template")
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
	certCtx := certificateContext(ctx, p, f, doc, verifyURL)
	inner, err := tpl.Execute(certCtx)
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
	paper := "A4 landscape"
	if format == "" || format == defaultPrintFormat {
		if design, hasCustom := resolveEffectiveCertificateDesign(ctx, p, doc); hasCustom {
			paper = design.paperSpec().CSSSize
		}
	}
	return ptpl.Execute(pongo2.Context{"title": doc.Name(), "css": string(css), "body": inner, "paper": paper})
}

func certificateContext(ctx context.Context, p *platform.Platform, f *files.Files, doc document.Doc, verifyURL string) pongo2.Context {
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

	design, hasCustom := resolveEffectiveCertificateDesign(ctx, p, doc)
	designCtx := certificateDesignContext(ctx, design, f)

	issue := ""
	switch design.IssueDateSource {
	case "today":
		issue = formatMediumDate(today(ctx, p))
	case "fixed":
		if t, err := time.Parse("2006-01-02", design.FixedIssueDate); err == nil {
			issue = formatMediumDate(t)
		}
	}
	if issue == "" {
		if d, ok := dateOf(doc["issue_date"]); ok {
			issue = formatMediumDate(d)
		}
	}

	institution := resolveMemberInstitution(ctx, p, doc)
	eventName := document.ToString(course["title"])
	if eventName == "" {
		eventName = doc.Str("batch_title")
	}
	if eventName == "" {
		eventName = doc.Str("certificate_title")
	}

	qrDataURL := ""
	showQR, _ := designCtx["show_qr_code"].(bool)
	if hasCustom && showQR && verifyURL != "" {
		if pngBytes, err := qrcode.Encode(verifyURL, qrcode.Medium, 256); err == nil {
			qrDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
		}
	}

	return pongo2.Context{
		"doc":               map[string]any(doc),
		"has_custom_design": hasCustom,
		"design":            designCtx,
		"member":            map[string]any{"full_name": document.ToString(fullName)},
		"institution":       institution,
		"course":            course,
		"event_name":        eventName,
		"logo":              localAsset(ctx, f, document.ToString(logo)),
		"brand_name":        document.ToString(brand),
		"instructors":       instructors,
		"issue_date":        issue,
		"qr_data_url":       qrDataURL,
		"verify_url":        verifyURL,
	}
}

func resolveMemberInstitution(ctx context.Context, p *platform.Platform, doc document.Doc) string {
	if inst := strings.TrimSpace(doc.Str("institution")); inst != "" {
		return inst
	}
	member := doc.Str("member")
	if member == "" || p == nil || p.Pool == nil {
		return ""
	}
	q := p.Model.DB(ctx)
	if v, _ := p.Store.Value(ctx, q, "User", member, "college"); strings.TrimSpace(document.ToString(v)) != "" {
		return strings.TrimSpace(document.ToString(v))
	}
	var inst string
	_ = q.QueryRow(ctx, `SELECT company FROM work_experience WHERE parent = $1 AND coalesce(company, '') <> '' ORDER BY current DESC, idx ASC LIMIT 1`, member).Scan(&inst)
	if strings.TrimSpace(inst) != "" {
		return strings.TrimSpace(inst)
	}
	_ = q.QueryRow(ctx, `SELECT institution_name FROM education_detail WHERE parent = $1 AND coalesce(institution_name, '') <> '' ORDER BY idx ASC LIMIT 1`, member).Scan(&inst)
	return strings.TrimSpace(inst)
}

// localAsset turns a site file URL into a file:// URL (when stored on local disk)
// or a data: URI (when stored in S3) so the headless PDF renderer can load it.
func localAsset(ctx context.Context, f *files.Files, u string) string {
	if f == nil || u == "" {
		return u
	}
	if p := f.PathFor(u); p != "" {
		if _, err := os.Stat(p); err == nil {
			path := filepath.ToSlash(p)
			if runtime.GOOS == "windows" {
				path = "/" + path
			}
			return (&url.URL{Scheme: "file", Path: path}).String()
		}
		if f.S3 != nil {
			if data, ct, err := f.ReadBytes(ctx, u); err == nil && len(data) > 0 {
				if ct == "" {
					ct = "application/octet-stream"
				}
				return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data)
			}
		}
		path := filepath.ToSlash(p)
		if runtime.GOOS == "windows" {
			path = "/" + path
		}
		return (&url.URL{Scheme: "file", Path: path}).String()
	}
	return u
}

func findPDFTool() (string, string) {
	for _, t := range pdfTools {
		if path, err := exec.LookPath(t); err == nil {
			return t, path
		}
	}
	if runtime.GOOS == "windows" {
		for _, base := range []string{os.Getenv("PROGRAMFILES"), os.Getenv("PROGRAMFILES(X86)")} {
			for _, part := range []string{"Google/Chrome/Application/chrome.exe", "Microsoft/Edge/Application/msedge.exe"} {
				path := filepath.Join(base, filepath.FromSlash(part))
				if base != "" {
					if _, err := os.Stat(path); err == nil {
						return "chrome", path
					}
				}
			}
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
		orientation := "Landscape"
		if strings.Contains(html, "size: A4 portrait;") {
			orientation = "Portrait"
		}
		cmd = exec.CommandContext(ctx, bin, "--quiet", "--enable-local-file-access", "-O", orientation, in, out)
	} else {
		fileURL := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(in)}).String()
		if runtime.GOOS != "windows" {
			fileURL = (&url.URL{Scheme: "file", Path: in}).String()
		}
		cmd = exec.CommandContext(ctx, bin, "--headless", "--disable-gpu", "--no-sandbox", "--no-first-run",
			"--user-data-dir="+filepath.Join(dir, "profile"), "--no-pdf-header-footer", "--print-to-pdf-no-header",
			"--print-to-pdf="+out, fileURL)
	}
	msg, runErr := cmd.CombinedOutput()
	pdf, err := os.ReadFile(out)
	if err != nil || len(pdf) == 0 {
		return nil, compat.Validation("PDF generation with %s failed: %v %s", tool, runErr, strings.TrimSpace(string(msg)))
	}
	return pdf, nil
}
