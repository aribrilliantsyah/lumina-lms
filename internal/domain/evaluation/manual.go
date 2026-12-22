package evaluation

// Manual certificates: the Certificates admin page issues a certificate either
// from a template (generated PDF) or from an uploaded PDF, with a certificate
// number that is unique and generated when left empty. Anyone holding the
// number can verify it on /verify.

import (
	"context"
	"fmt"
	"net/http"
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
	if err := validateCertificateDesign(d); err != nil {
		return err
	}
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

// nextCertificateNumber returns CERT-<issue year>-00001 by default, or formats
// using design_json / default_certificate_design numberFormat when configured.
func nextCertificateNumber(ctx context.Context, p *platform.Platform, tx store.DB, d document.Doc) (string, error) {
	refDate := time.Now()
	if t, ok := dateOf(d["issue_date"]); ok {
		refDate = t
	}
	var q store.DB = p.Model.DB(ctx)
	if tx != nil {
		q = tx
	}

	numberFormat := ""
	if raw, checkEnabled := resolveCertificateDesignRaw(ctx, p, q, d); raw != "" {
		if parsed, err := parseCertificateDesign(raw); err == nil && (!checkEnabled || parsed.enabled()) && parsed.NumberFormat != "" {
			numberFormat = parsed.NumberFormat
		}
	}

	if numberFormat != "" {
		eventTitle := resolveCertificateEventTitle(ctx, p, q, d)
		abbr := abbreviateEventTitle(eventTitle)
		seriesKey := fmt.Sprintf("CERT-%s-%d", abbr, refDate.Year())
		for range 50 {
			n, err := store.NextSeries(ctx, q, seriesKey)
			if err != nil {
				return "", err
			}
			seq := fmt.Sprintf("%04d", n)
			num := strings.NewReplacer(
				"{YEAR}", fmt.Sprintf("%04d", refDate.Year()),
				"{MONTH}", fmt.Sprintf("%02d", int(refDate.Month())),
				"{DAY}", fmt.Sprintf("%02d", refDate.Day()),
				"{EVENT}", abbr,
				"{SEQ}", seq,
				"{REG}", fmt.Sprintf("LMS-%s", seq),
				"{TICKET}", fmt.Sprintf("CERT-%s", seq),
			).Replace(numberFormat)
			if len(num) > 64 {
				num = num[:64]
			}
			if !certNumberRe.MatchString(num) {
				break
			}
			var taken bool
			_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lms_certificate WHERE lower(certificate_number) = lower($1))`, num).Scan(&taken)
			if !taken {
				return num, nil
			}
		}
	}

	prefix := fmt.Sprintf("CERT-%d-", refDate.Year())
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

func resolveCertificateEventTitle(ctx context.Context, p *platform.Platform, q store.DB, d document.Doc) string {
	if c := d.Str("course"); c != "" {
		if v, _ := p.Store.Value(ctx, q, "LMS Course", c, "title"); document.ToString(v) != "" {
			return document.ToString(v)
		}
		return c
	}
	if b := d.Str("batch_name"); b != "" {
		if v, _ := p.Store.Value(ctx, q, "LMS Batch", b, "title"); document.ToString(v) != "" {
			return document.ToString(v)
		}
		return b
	}
	return d.Str("certificate_title")
}

func abbreviateEventTitle(title string) string {
	cleaned := strings.NewReplacer("/", " ", "\\", " ", "_", " ", ":", " ", "-", " ").Replace(strings.TrimSpace(title))
	if cleaned == "" {
		return "EVENT"
	}
	var words []string
	for _, w := range strings.Fields(cleaned) {
		var alnum strings.Builder
		for _, r := range w {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				alnum.WriteRune(r)
			}
		}
		if alnum.Len() > 0 {
			words = append(words, alnum.String())
		}
	}
	if len(words) == 0 {
		return "EVENT"
	}
	if len(words) == 1 {
		up := strings.ToUpper(words[0])
		if len(up) > 6 {
			return up[:6]
		}
		return up
	}
	stop := map[string]bool{
		"dan": true, "and": true, "atau": true, "or": true, "of": true, "in": true,
		"on": true, "at": true, "to": true, "for": true, "with": true, "the": true,
		"di": true, "ke": true, "dari": true, "pada": true, "untuk": true, "dengan": true,
	}
	var filtered []string
	for _, w := range words {
		if !stop[strings.ToLower(w)] {
			filtered = append(filtered, w)
		}
	}
	useWords := words
	if len(filtered) >= 2 {
		useWords = filtered
	}
	var abbr strings.Builder
	for _, w := range useWords {
		if len(w) <= 3 {
			abbr.WriteString(strings.ToUpper(w))
		} else {
			abbr.WriteString(strings.ToUpper(w[:1]))
		}
	}
	res := abbr.String()
	if len(res) > 8 {
		return res[:8]
	}
	if res == "" {
		return "EVENT"
	}
	return res
}

// uploadedPDF serves the uploaded file of an Uploaded certificate, if any.
// It returns handled=false for generated certificates.
func uploadedPDF(c *echo.Context, f *files.Files, doc document.Doc) (bool, error) {
	if doc.Str("source") != sourceUploaded || doc.Str("certificate_file") == "" || f == nil {
		return false, nil
	}
	if f.PathFor(doc.Str("certificate_file")) == "" {
		return true, compat.Validation("The uploaded certificate file is not stored on this server.")
	}
	b, _, err := f.ReadBytes(c.Request().Context(), doc.Str("certificate_file"))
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
