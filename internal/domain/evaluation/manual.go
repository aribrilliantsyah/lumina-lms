package evaluation

// Manual certificates: the Certificates admin page issues a certificate either
// from a template (generated PDF) or from an uploaded PDF, with a certificate
// number that is unique and generated when left empty. Anyone holding the
// number can verify it on /verify.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	sourceGenerated = "Generated"
	sourceUploaded  = "Uploaded"
)

// certNumberRe keeps numbers printable on paper and safe in a URL.
var certNumberRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`)

func registerManualCertificates(p *platform.Platform) {
	p.Hooks.On("LMS Certificate", hooks.Validate, func(hc *hooks.Ctx) error {
		return prepareCertificate(hc.Ctx, p, hc)
	})
}

// prepareCertificate normalises source/template/file and assigns a number.
func prepareCertificate(ctx context.Context, p *platform.Platform, hc *hooks.Ctx) error {
	d := hc.Doc
	src := d.Str("source")
	if src == "" {
		src = sourceGenerated
	}
	if src != sourceGenerated && src != sourceUploaded {
		return compat.Validation("Source must be Generated or Uploaded.")
	}
	d["source"] = src
	switch src {
	case sourceUploaded:
		u := d.Str("certificate_file")
		if u == "" {
			return compat.Validation("Upload the certificate PDF, or switch Source to Generated.")
		}
		if !strings.HasSuffix(strings.ToLower(strings.SplitN(u, "?", 2)[0]), ".pdf") {
			return compat.Validation("The uploaded certificate must be a PDF file.")
		}
	default:
		if d.Str("template") == "" {
			d["template"] = defaultPrintFormat
		}
	}

	num := strings.TrimSpace(d.Str("certificate_number"))
	if num == "" {
		if hc.Old != nil && hc.Old.Str("certificate_number") != "" {
			num = hc.Old.Str("certificate_number")
		} else {
			n, err := nextCertificateNumber(ctx, p, hc.Tx, d)
			if err != nil {
				return err
			}
			num = n
		}
	}
	if !certNumberRe.MatchString(num) {
		return compat.Validation("Certificate Number may only use letters, digits and . _ / - (max 64).")
	}
	d["certificate_number"] = num
	var q store.DB = p.Model.DB(ctx)
	if hc.Tx != nil {
		q = hc.Tx
	}
	var other string
	_ = q.QueryRow(ctx, `SELECT name FROM lms_certificate WHERE lower(certificate_number) = lower($1) AND name <> $2 LIMIT 1`,
		num, d.Name()).Scan(&other)
	if other != "" {
		return compat.Validation("Certificate Number %s is already used by another certificate.", num)
	}
	return nil
}

// nextCertificateNumber returns CERT-<issue year>-00001, counting per year.
func nextCertificateNumber(ctx context.Context, p *platform.Platform, tx store.DB, d document.Doc) (string, error) {
	year := time.Now().Year()
	if t, ok := dateOf(d["issue_date"]); ok {
		year = t.Year()
	}
	prefix := fmt.Sprintf("CERT-%d-", year)
	var q store.DB = p.Model.DB(ctx)
	if tx != nil {
		q = tx
	}
	for range 50 {
		n, err := store.NextSeries(ctx, q, prefix)
		if err != nil {
			return "", err
		}
		num := fmt.Sprintf("%s%05d", prefix, n)
		var taken bool
		_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lms_certificate WHERE lower(certificate_number) = lower($1))`, num).Scan(&taken)
		if !taken {
			return num, nil
		}
	}
	return "", compat.Validation("Could not allocate a certificate number; enter one manually.")
}

// uploadedPDF serves the uploaded file of an Uploaded certificate, if any.
// It returns handled=false for generated certificates.
func uploadedPDF(c *echo.Context, f *files.Files, doc document.Doc) (bool, error) {
	if doc.Str("source") != sourceUploaded || doc.Str("certificate_file") == "" || f == nil {
		return false, nil
	}
	path := f.PathFor(doc.Str("certificate_file"))
	if path == "" {
		return true, compat.Validation("The uploaded certificate file is not stored on this server.")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return true, compat.Validation("The uploaded certificate file is missing.")
	}
	name := doc.Str("certificate_number")
	if name == "" {
		name = doc.Name()
	}
	filename := strings.NewReplacer(" ", "-", "/", "-").Replace(name) + ".pdf"
	c.Response().Header().Set("Content-Disposition", `inline; filename="`+filename+`"`)
	return true, c.Blob(http.StatusOK, "application/pdf", b)
}

// Verification is what /verify shows for a certificate number.
type Verification struct {
	Number, Member, Course, Batch, Grade, Evaluator string
	IssueDate, ExpiryDate                           string
	Expired                                         bool
}

// VerifyCertificate looks a certificate up by its number (case-insensitive).
// Only published certificates are verifiable by the public.
func VerifyCertificate(ctx context.Context, p *platform.Platform, number string) (*Verification, error) {
	number = strings.TrimSpace(number)
	if number == "" || !certNumberRe.MatchString(number) {
		return nil, nil
	}
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT certificate_number, coalesce(member_name, member),
		coalesce(nullif(course_title, ''), nullif(certificate_title, ''), ''),
		coalesce(batch_title, ''), coalesce(grade, ''), coalesce(evaluator_name, ''), issue_date, expiry_date
		FROM lms_certificate WHERE lower(certificate_number) = lower($1) AND published = 1 LIMIT 1`, number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var v Verification
	var issue, expiry *time.Time
	if err := rows.Scan(&v.Number, &v.Member, &v.Course, &v.Batch, &v.Grade, &v.Evaluator, &issue, &expiry); err != nil {
		return nil, err
	}
	if issue != nil {
		v.IssueDate = formatMediumDate(*issue)
	}
	if expiry != nil {
		v.ExpiryDate = formatMediumDate(*expiry)
		v.Expired = expiry.Before(time.Now().Truncate(24 * time.Hour))
	}
	return &v, nil
}
