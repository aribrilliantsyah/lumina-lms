package job

import (
	"context"
	"embed"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v6"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

// render renders one embedded email template (copied from lms/templates/emails).
func render(name string, args pongo2.Context) (string, error) {
	src, err := templateFS.ReadFile("templates/" + name + ".html")
	if err != nil {
		return "", err
	}
	tpl, err := pongo2.FromBytes(src)
	if err != nil {
		return "", err
	}
	return tpl.Execute(args)
}

func registerControllers(p *platform.Platform, f *files.Files) {
	p.Hooks.On(DocJob, hooks.BeforeInsert, func(hc *hooks.Ctx) error { return autonameJob(hc) })
	p.Hooks.On(DocJob, hooks.Validate, func(hc *hooks.Ctx) error { return validateJob(p, f, hc) })
	p.Hooks.On(DocApplication, hooks.Validate, func(hc *hooks.Ctx) error { return validateApplication(p, hc) })
	p.Hooks.On(DocApplication, hooks.AfterInsert, func(hc *hooks.Ctx) error { return afterInsertApplication(p, f, hc) })
}

var slugNotAllowed = regexp.MustCompile(`[^a-z0-9]+`)

// autonameJob ports JobOpportunity.autoname, including its quirks: the "$"
// in the title pattern and the uniqueness check against LMS Course names.
func autonameJob(hc *hooks.Ctx) error {
	// Frappe clears any client-supplied name before calling autoname.
	d := hc.Doc
	used, err := pluck(hc.Ctx, hc.Tx, `SELECT name FROM lms_course`)
	if err != nil {
		return err
	}
	d["name"] = slugify(d.Str("job_title")+"-$"+d.Str("company_name"), used)
	return nil
}

// slugify ports lms.lms.utils.slugify.
func slugify(title string, used []string) string {
	slug := strings.Trim(slugNotAllowed.ReplaceAllString(strings.ToLower(title), "-"), "-")
	taken := map[string]bool{}
	for _, u := range used {
		taken[u] = true
	}
	if !taken[slug] {
		return slug
	}
	for n := 2; ; n++ {
		cand := slug + "-" + strconv.Itoa(n)
		if !taken[cand] {
			return cand
		}
	}
}

func validateJob(p *platform.Platform, f *files.Files, hc *hooks.Ctx) error {
	d := hc.Doc
	if !validURL(d.Str("company_website")) {
		return compat.Validation("'<strong>%s</strong>' is not a valid URL", d.Str("company_website"))
	}
	if err := validateAttachableFile(hc, "company_logo", "Company Logo"); err != nil {
		return err
	}
	img, err := validateImage(hc.Ctx, f, hc.Tx, hc.Actor.User, d.Str("company_logo"))
	if err != nil {
		return err
	}
	if img != d.Str("company_logo") {
		d["company_logo"] = img
	}
	return nil
}

// validURL ports frappe.utils.validate_url(txt, valid_schemes=["http", "https"]).
func validURL(txt string) bool {
	u, err := url.Parse(txt)
	if err != nil {
		return false
	}
	ok := u.Host != "" || strings.HasPrefix(txt, "/")
	return ok && (u.Scheme == "http" || u.Scheme == "https")
}

func validateApplication(p *platform.Platform, hc *hooks.Ctx) error {
	d := hc.Doc
	// Python checks existence without excluding the document itself, so any
	// re-save of an application fails the same way.
	var n int
	if err := hc.Tx.QueryRow(hc.Ctx, `SELECT count(*) FROM lms_job_application WHERE job = $1 AND "user" = $2`,
		d.Str("job"), d.Str("user")).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return compat.Validation("You have already applied for this job.")
	}
	if err := validateAttachableFile(hc, "resume", "Resume"); err != nil {
		return err
	}
	if r := d.Str("resume"); r != "" {
		file, err := attachableFile(hc.Ctx, hc.Tx, r, d, hc.Actor.User)
		if err != nil {
			return err
		}
		if file == nil {
			return compat.Validation("Please upload the resume again. The uploaded file could not be found.")
		}
	}
	return nil
}

// afterInsertApplication ports LMSJobApplication.after_insert. The DocShare
// to the job owner is modelled by the share rule in perms.go.
func afterInsertApplication(p *platform.Platform, f *files.Files, hc *hooks.Ctx) error {
	if !outgoingMailConfigured(hc.Ctx, p, hc.Tx) {
		return nil
	}
	return sendEmailToEmployer(p, f, hc)
}

func sendEmailToEmployer(p *platform.Platform, f *files.Files, hc *hooks.Ctx) error {
	d := hc.Doc
	company, err := p.Store.Value(hc.Ctx, hc.Tx, DocJob, d.Str("job"), "company_email_address")
	if err != nil && !model.IsNotFound(err) {
		return err
	}
	to := document.ToString(company)
	if to == "" {
		return nil
	}
	file, err := attachableFile(hc.Ctx, hc.Tx, d.Str("resume"), d, hc.Actor.User)
	if err != nil || file == nil {
		return err
	}
	content, err := readFile(f, file.Str("file_url"))
	if err != nil {
		return err
	}
	fullName, _ := p.Store.Value(hc.Ctx, hc.Tx, "User", d.Str("user"), "full_name")
	html, err := render("job_application", pongo2.Context{"full_name": document.ToString(fullName), "job_title": d.Str("job_title")})
	if err != nil {
		return err
	}
	mail := platform.Mail{To: []string{to}, Subject: "New Job Applicant", HTML: html,
		Attachments: []platform.Attachment{{Name: file.Str("file_name"), Content: content}}}
	model.AfterCommit(hc.Ctx, func() {
		if err := p.Mail.Send(context.WithoutCancel(hc.Ctx), mail); err != nil {
			p.Log.Error("job application email", "err", err)
		}
	})
	return nil
}

func readFile(f *files.Files, fileURL string) ([]byte, error) {
	path := f.PathFor(fileURL)
	if path == "" {
		return nil, compat.Validation("File %s is not stored locally", fileURL)
	}
	return os.ReadFile(path)
}

// outgoingMailConfigured mirrors the default outgoing Email Account / mail_login check.
func outgoingMailConfigured(ctx context.Context, p *platform.Platform, q store.DB) bool {
	if os.Getenv("LMS_SMTP_HOST") != "" {
		return true
	}
	if _, err := p.Store.Meta("Email Account"); err != nil {
		return false
	}
	n, _ := p.Store.Count(ctx, q, store.ListQuery{Doctype: "Email Account",
		Filters: store.Eq(map[string]any{"default_outgoing": 1, "enable_outgoing": 1})})
	return n > 0
}

// attachableFile ports utils.get_attachable_file: the File row at exactly
// fileURL that user may attach to doc (already attached to it, or unattached
// and owned by user).
func attachableFile(ctx context.Context, q store.DB, fileURL string, doc document.Doc, user string) (document.Doc, error) {
	rows, err := q.Query(ctx, `SELECT name, file_url, coalesce(file_name, ''), coalesce(attached_to_doctype, ''),
		coalesce(attached_to_name, ''), coalesce(owner, '') FROM file WHERE file_url = $1 ORDER BY creation`, fileURL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var attached, candidate document.Doc
	for rows.Next() {
		var name, u, fname, dt, dn, owner string
		if err := rows.Scan(&name, &u, &fname, &dt, &dn, &owner); err != nil {
			return nil, err
		}
		row := document.Doc{"name": name, "file_url": u, "file_name": fname}
		switch {
		case attached == nil && dt != "" && dt == doc.Doctype() && dn == doc.Name():
			attached = row
		case candidate == nil && dt == "" && dn == "" && owner == user && user != "Guest":
			candidate = row
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if attached != nil {
		return attached, nil
	}
	return candidate, nil
}

// validateAttachableFile ports utils.validate_attachable_file.
func validateAttachableFile(hc *hooks.Ctx, field, label string) error {
	u := hc.Doc.Str(field)
	if !strings.HasPrefix(u, "/private/") || (hc.Old != nil && hc.Old.Str(field) == u) {
		return nil
	}
	file, err := attachableFile(hc.Ctx, hc.Tx, u, hc.Doc, hc.Actor.User)
	if err != nil {
		return err
	}
	if file == nil {
		return compat.Permission("Please upload the file for %s again. Only a file you uploaded can be attached.", label)
	}
	return nil
}

// validateImage ports utils.validate_image: the user's own private upload is
// made public (and moved to the public directory so its new URL serves);
// anyone else's file stays private and the path is returned unchanged.
func validateImage(ctx context.Context, f *files.Files, q store.DB, user, path string) (string, error) {
	if path == "" || !strings.Contains(path, "/private") {
		return path, nil
	}
	own, err := pluck(ctx, q, `SELECT name FROM file WHERE file_url = $1 AND owner = $2`, path, user)
	if err != nil || len(own) == 0 {
		return path, err
	}
	public := strings.Replace(path, "/private", "", 1)
	if src, dst := f.PathFor(path), f.PathFor(public); src != "" && dst != "" {
		if _, err := os.Stat(src); err == nil {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return "", err
			}
			if err := os.Rename(src, dst); err != nil {
				return "", err
			}
		}
	}
	if _, err := q.Exec(ctx, `UPDATE file SET is_private = 0, file_url = $2 WHERE name = ANY($1)`, own, public); err != nil {
		return "", err
	}
	return public, nil
}
