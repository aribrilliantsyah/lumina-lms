package extapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
)

// Participant is the external view of a learner account.
type Participant struct {
	ID          string       `json:"id"`
	Email       string       `json:"email"`
	FullName    string       `json:"full_name"`
	FirstName   string       `json:"first_name"`
	LastName    string       `json:"last_name"`
	Username    string       `json:"username"`
	Enabled     bool         `json:"enabled"`
	ExternalID  string       `json:"external_id,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	LastLogin   *time.Time   `json:"last_login"`
	Enrollments []Enrollment `json:"enrollments,omitempty"`
}

// Enrollment is one course or batch a participant is in.
type Enrollment struct {
	Type     string     `json:"type"` // course | batch
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Progress *float64   `json:"progress,omitempty"`
	Since    *time.Time `json:"since"`
}

// sys runs model writes as the system, tagged with the key for the audit trail.
func (a *API) sys(c *echo.Context) context.Context {
	return model.Sudo(actor.With(c.Request().Context(), actor.System))
}

const participantCols = `u.name, coalesce(u.email,''), coalesce(u.full_name,''), coalesce(u.first_name,''),
	coalesce(u.last_name,''), coalesce(u.username,''), u.enabled = 1, coalesce(u.external_id,''),
	u.creation, u.last_login`

// isParticipant limits the API to learner accounts: never system/staff users.
const isParticipant = `u.name NOT IN ('Administrator','Guest') AND coalesce(u.user_type,'') <> 'System User'
	AND NOT EXISTS (SELECT 1 FROM has_role r WHERE r.parent = u.name AND r.role IN ('System Manager','Moderator','Course Creator','Batch Evaluator'))`

func scanParticipant(row interface{ Scan(...any) error }) (Participant, error) {
	var p Participant
	err := row.Scan(&p.ID, &p.Email, &p.FullName, &p.FirstName, &p.LastName, &p.Username, &p.Enabled, &p.ExternalID,
		&p.CreatedAt, &p.LastLogin)
	return p, err
}

// pathID is the :id path parameter, percent-decoded so "budi%40example.com"
// and "budi@example.com" both work (spec §3.3).
func pathID(c *echo.Context) string {
	raw := c.Param("id")
	if id, err := url.PathUnescape(raw); err == nil {
		return id
	}
	return raw
}

func (a *API) loadParticipant(ctx context.Context, id string) (*Participant, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	p, err := scanParticipant(a.P.Pool.QueryRow(ctx, `SELECT `+participantCols+` FROM "user" u
		WHERE (lower(u.name) = $1 OR lower(u.email) = $1 OR lower(u.username) = $1) AND `+isParticipant+` LIMIT 1`, id))
	if err != nil {
		return nil, nil //nolint:nilerr // not found
	}
	p.Enrollments, _ = a.enrollments(ctx, p.ID)
	return &p, nil
}

func (a *API) enrollments(ctx context.Context, user string) ([]Enrollment, error) {
	rows, err := a.P.Pool.Query(ctx, `
		SELECT 'course', e.course, coalesce(c.title,''), e.progress::float8, e.creation FROM lms_enrollment e
		  LEFT JOIN lms_course c ON c.name = e.course WHERE e.member = $1
		UNION ALL
		SELECT 'batch', b.batch, coalesce(lb.title,''), NULL, b.creation FROM lms_batch_enrollment b
		  LEFT JOIN lms_batch lb ON lb.name = b.batch WHERE b.member = $1
		ORDER BY 5`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Enrollment{}
	for rows.Next() {
		var e Enrollment
		if err := rows.Scan(&e.Type, &e.ID, &e.Title, &e.Progress, &e.Since); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GET /api/v1/participants?q=&enabled=&page=&per_page=
func (a *API) listParticipants(c *echo.Context) error {
	ctx := c.Request().Context()
	page, _ := strconv.Atoi(c.QueryParam("page"))
	per, _ := strconv.Atoi(c.QueryParam("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 100 {
		per = 25
	}
	where := []string{isParticipant}
	args := []any{}
	if q := strings.TrimSpace(c.QueryParam("q")); q != "" {
		args = append(args, "%"+strings.ToLower(q)+"%")
		where = append(where, `(lower(u.email) LIKE $1 OR lower(coalesce(u.full_name,'')) LIKE $1 OR lower(coalesce(u.username,'')) LIKE $1)`)
	}
	switch c.QueryParam("enabled") {
	case "true", "1":
		where = append(where, "u.enabled = 1")
	case "false", "0":
		where = append(where, "u.enabled = 0")
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.P.Pool.QueryRow(ctx, `SELECT count(*) FROM "user" u WHERE `+cond, args...).Scan(&total); err != nil {
		return err
	}
	args = append(args, per, (page-1)*per)
	n := len(args)
	rows, err := a.P.Pool.Query(ctx, `SELECT `+participantCols+` FROM "user" u WHERE `+cond+
		` ORDER BY u.creation DESC LIMIT $`+strconv.Itoa(n-1)+` OFFSET $`+strconv.Itoa(n), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	data := []Participant{}
	for rows.Next() {
		p, err := scanParticipant(rows)
		if err != nil {
			return err
		}
		data = append(data, p)
	}
	return c.JSON(http.StatusOK, map[string]any{"data": data, "meta": map[string]any{"page": page, "per_page": per, "total": total}})
}

// GET /api/v1/participants/:id   (id = email, username or user id)
func (a *API) getParticipant(c *echo.Context) error {
	p, err := a.loadParticipant(c.Request().Context(), pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	return c.JSON(http.StatusOK, map[string]any{"data": p})
}

// EnrolledCourse is a course a participant is enrolled in, with progress.
type EnrolledCourse struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	ImageURL   string     `json:"image_url"`
	Progress   float64    `json:"progress"`
	Completed  bool       `json:"completed"`
	EnrolledAt *time.Time `json:"enrolled_at"`
	URL        string     `json:"url"`
	SSOURL     string     `json:"sso_url"`
}

// IssuedCertificate is a certificate earned by a participant.
type IssuedCertificate struct {
	ID          string `json:"id"`
	Number      string `json:"number"`
	CourseID    string `json:"course_id"`
	Title       string `json:"title"`
	IssueDate   string `json:"issue_date"`
	ExpiryDate  string `json:"expiry_date,omitempty"`
	Published   bool   `json:"published"`
	VerifyURL   string `json:"verify_url"`
	DownloadURL string `json:"download_url"`
}

// PendingCourseOrder is an unpaid QRIS order for a course.
type PendingCourseOrder struct {
	OrderID         string     `json:"order_id"`
	CourseID        string     `json:"course_id"`
	CourseTitle     string     `json:"course_title"`
	BaseAmount      int64      `json:"base_amount,omitempty"`
	UniqueCode      int        `json:"unique_code,omitempty"`
	Amount          int64      `json:"amount"`
	Status          string     `json:"status"`
	ProofUploaded   bool       `json:"proof_uploaded,omitempty"`
	ProofUploadedAt *time.Time `json:"proof_uploaded_at,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at"`
	PayURL          string     `json:"pay_url"`
}

// ParticipantTrainings is the learner's training summary for external dashboards.
type ParticipantTrainings struct {
	ParticipantID string               `json:"participant_id"`
	Email         string               `json:"email"`
	FullName      string               `json:"full_name"`
	Courses       []EnrolledCourse     `json:"courses"`
	Certificates  []IssuedCertificate  `json:"certificates"`
	PendingOrders []PendingCourseOrder `json:"pending_orders"`
}

// GET /api/v1/participants/:id/trainings
func (a *API) getParticipantTrainings(c *echo.Context) error {
	ctx := c.Request().Context()
	p, err := a.loadParticipant(ctx, pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	base := baseURL(c)
	out := ParticipantTrainings{
		ParticipantID: p.ID,
		Email:         p.Email,
		FullName:      p.FullName,
		Courses:       []EnrolledCourse{},
		Certificates:  []IssuedCertificate{},
		PendingOrders: []PendingCourseOrder{},
	}

	cRows, err := a.P.Pool.Query(ctx, `
		SELECT e.course, coalesce(c.title,''), coalesce(c.image,''), coalesce(e.progress::float8, 0), e.creation
		FROM lms_enrollment e
		LEFT JOIN lms_course c ON c.name = e.course
		WHERE e.member = $1
		ORDER BY e.creation DESC`, p.ID)
	if err != nil {
		return err
	}
	defer cRows.Close()
	for cRows.Next() {
		var ec EnrolledCourse
		var img string
		if err := cRows.Scan(&ec.ID, &ec.Title, &img, &ec.Progress, &ec.EnrolledAt); err != nil {
			return err
		}
		ec.Completed = ec.Progress >= 100
		ec.ImageURL = absURL(base, img)
		coursePath := "/lms/courses/" + url.PathEscape(ec.ID)
		ec.URL = base + coursePath
		ec.SSOURL = base + "/sso/dak/start?redirect-to=" + url.QueryEscape(coursePath)
		out.Courses = append(out.Courses, ec)
	}
	if err := cRows.Err(); err != nil {
		return err
	}

	certRows, err := a.P.Pool.Query(ctx, `
		SELECT name,
		       coalesce(nullif(certificate_number,''), name),
		       coalesce(course,''),
		       coalesce(nullif(certificate_title,''), nullif(course_title,''), nullif(batch_title,''), course, batch_name, ''),
		       coalesce(issue_date::text, ''),
		       coalesce(expiry_date::text, ''),
		       coalesce(published, 0) = 1,
		       coalesce(certificate_file, '')
		FROM lms_certificate
		WHERE member = $1 AND coalesce(published, 0) = 1
		ORDER BY issue_date DESC NULLS LAST, creation DESC`, p.ID)
	if err != nil {
		return err
	}
	defer certRows.Close()
	for certRows.Next() {
		var cert IssuedCertificate
		var certFile string
		if err := certRows.Scan(&cert.ID, &cert.Number, &cert.CourseID, &cert.Title, &cert.IssueDate, &cert.ExpiryDate, &cert.Published, &certFile); err != nil {
			return err
		}
		cert.VerifyURL = base + "/verify?number=" + url.QueryEscape(cert.Number)
		if certFile != "" {
			cert.DownloadURL = absURL(base, certFile)
		} else if cert.CourseID != "" {
			cert.DownloadURL = base + "/sso/dak/start?redirect-to=" + url.QueryEscape("/lms/courses/"+url.PathEscape(cert.CourseID))
		}
		out.Certificates = append(out.Certificates, cert)
	}
	if err := certRows.Err(); err != nil {
		return err
	}

	// Pending QRIS orders (if table exists; ignore undefined_table in case tests run before migration).
	oRows, err := a.P.Pool.Query(ctx, `
		SELECT o.order_id, o.course, coalesce(c.title, o.course), o.base_amount, o.unique_code, o.amount, o.status,
		       (coalesce(o.proof_url, '') <> ''), o.proof_uploaded_at, o.expires_at
		FROM qris_course_orders o
		LEFT JOIN lms_course c ON c.name = o.course
		WHERE o.member = $1 AND o.status = 'pending' AND (o.expires_at IS NULL OR o.expires_at > now())
		ORDER BY o.created_at DESC`, p.ID)
	if err == nil {
		defer oRows.Close()
		for oRows.Next() {
			var po PendingCourseOrder
			if err := oRows.Scan(&po.OrderID, &po.CourseID, &po.CourseTitle, &po.BaseAmount, &po.UniqueCode, &po.Amount, &po.Status, &po.ProofUploaded, &po.ProofUploadedAt, &po.ExpiresAt); err != nil {
				return err
			}
			payPath := "/lms/billing/course/" + url.PathEscape(po.CourseID)
			po.PayURL = base + "/sso/dak/start?redirect-to=" + url.QueryEscape(payPath)
			out.PendingOrders = append(out.PendingOrders, po)
		}
	}

	return c.JSON(http.StatusOK, map[string]any{"data": out})
}

type participantInput struct {
	Email      *string `json:"email"`
	FullName   *string `json:"full_name"`
	FirstName  *string `json:"first_name"`
	LastName   *string `json:"last_name"`
	Username   *string `json:"username"`
	Password   *string `json:"password"`
	Enabled    *bool   `json:"enabled"`
	ExternalID *string `json:"external_id"`
	SendInvite bool    `json:"send_invite"`
}

// errBadBody is a JSON body that does not match the documented fields.
type errBadBody struct{ msg string }

func (e errBadBody) Error() string { return e.msg }

// bind decodes the body strictly; unknown fields (e.g. "role") are refused.
func bind(c *echo.Context, v any) error {
	dec := json.NewDecoder(io.LimitReader(c.Request().Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadBody{"Request body must be JSON matching the documented fields: " + err.Error()}
	}
	return nil
}

func badBody(c *echo.Context, err error) error {
	info(c).errMsg = err.Error()
	return jsonError(c, http.StatusBadRequest, "invalid_body", err.Error())
}

func validationErr(c *echo.Context, field, msg string) error {
	info(c).errMsg = field + ": " + msg
	return c.JSON(http.StatusUnprocessableEntity, map[string]any{"error": map[string]any{
		"code": "validation_failed", "message": msg, "field": field}})
}

func validEmail(s string) bool {
	m, err := mail.ParseAddress(s)
	return err == nil && m.Address == s && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

func names(in participantInput) (string, string) {
	first, last := "", ""
	if in.FirstName != nil {
		first = strings.TrimSpace(*in.FirstName)
	}
	if in.LastName != nil {
		last = strings.TrimSpace(*in.LastName)
	}
	if first == "" && in.FullName != nil {
		parts := strings.Fields(*in.FullName)
		if len(parts) > 0 {
			first = parts[0]
			if last == "" && len(parts) > 1 {
				last = strings.Join(parts[1:], " ")
			}
		}
	}
	return first, last
}

// POST /api/v1/participants
func (a *API) createParticipant(c *echo.Context) error {
	var in participantInput
	if err := bind(c, &in); err != nil {
		return badBody(c, err)
	}
	if in.Email == nil || !validEmail(strings.ToLower(strings.TrimSpace(*in.Email))) {
		return validationErr(c, "email", "A valid email is required.")
	}
	email := strings.ToLower(strings.TrimSpace(*in.Email))
	first, last := names(in)
	if first == "" {
		return validationErr(c, "full_name", "full_name or first_name is required.")
	}
	if in.Password != nil && len(*in.Password) < 8 {
		return validationErr(c, "password", "Password must be at least 8 characters.")
	}
	ctx := a.sys(c)
	if existing, _ := a.loadParticipant(ctx, email); existing != nil {
		return c.JSON(http.StatusConflict, map[string]any{"error": map[string]any{"code": "already_exists",
			"message": "A participant with this email already exists.", "id": existing.ID}})
	}
	var exists bool
	_ = a.P.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM "user" WHERE lower(name) = $1 OR lower(email) = $1)`, email).Scan(&exists)
	if exists {
		return c.JSON(http.StatusConflict, map[string]any{"error": map[string]any{"code": "already_exists",
			"message": "This email belongs to a staff account and cannot be managed through the API."}})
	}
	doc := document.Doc{"doctype": "User", "name": email, "email": email, "first_name": first, "last_name": last,
		"enabled": 1, "user_type": "Website User", "roles": []any{map[string]any{"role": "LMS Student"}}}
	if in.Username != nil && strings.TrimSpace(*in.Username) != "" {
		doc["username"] = strings.ToLower(strings.TrimSpace(*in.Username))
	}
	if in.Enabled != nil && !*in.Enabled {
		doc["enabled"] = 0
	}
	if in.ExternalID != nil {
		doc["external_id"] = truncate(strings.TrimSpace(*in.ExternalID), 140)
	}
	if _, err := a.P.Model.Insert(ctx, doc); err != nil {
		return a.modelErr(c, err)
	}
	if in.Password != nil {
		if err := setPassword(ctx, a, email, *in.Password); err != nil {
			return err
		}
	}
	invited := false
	if in.SendInvite && in.Password == nil {
		invited, _ = SendInvite(ctx, c, email)
	}
	p, err := a.loadParticipant(ctx, email)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, map[string]any{"data": p, "invite_sent": invited})
}

// PATCH /api/v1/participants/:id
func (a *API) updateParticipant(c *echo.Context) error {
	ctx := a.sys(c)
	p, err := a.loadParticipant(ctx, pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	var in participantInput
	if err := bind(c, &in); err != nil {
		return badBody(c, err)
	}
	if in.Email != nil && strings.ToLower(strings.TrimSpace(*in.Email)) != p.Email {
		return validationErr(c, "email", "Email cannot be changed through the API.")
	}
	vals := document.Doc{}
	if in.FirstName != nil || in.FullName != nil || in.LastName != nil {
		first, last := names(in)
		if first == "" {
			return validationErr(c, "first_name", "first_name cannot be empty.")
		}
		vals["first_name"], vals["last_name"] = first, last
	}
	if in.Username != nil {
		vals["username"] = strings.ToLower(strings.TrimSpace(*in.Username))
	}
	if in.Enabled != nil {
		vals["enabled"] = map[bool]int{true: 1, false: 0}[*in.Enabled]
	}
	if in.ExternalID != nil {
		vals["external_id"] = truncate(strings.TrimSpace(*in.ExternalID), 140)
	}
	if in.Password != nil {
		if len(*in.Password) < 8 {
			return validationErr(c, "password", "Password must be at least 8 characters.")
		}
	}
	if len(vals) > 0 {
		if _, err := a.P.Model.Update(ctx, "User", p.ID, vals); err != nil {
			return a.modelErr(c, err)
		}
	}
	if in.Password != nil {
		if err := setPassword(ctx, a, p.ID, *in.Password); err != nil {
			return err
		}
	}
	if in.Enabled != nil && !*in.Enabled {
		_, _ = a.P.Pool.Exec(ctx, `DELETE FROM sessions WHERE user_name = $1`, p.ID)
	}
	p, err = a.loadParticipant(ctx, p.ID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"data": p})
}

// DELETE /api/v1/participants/:id — deactivates (keeps history, certificates).
func (a *API) deactivateParticipant(c *echo.Context) error {
	ctx := a.sys(c)
	p, err := a.loadParticipant(ctx, pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	if _, err := a.P.Model.Update(ctx, "User", p.ID, document.Doc{"enabled": 0}); err != nil {
		return a.modelErr(c, err)
	}
	_, _ = a.P.Pool.Exec(ctx, `DELETE FROM sessions WHERE user_name = $1`, p.ID)
	return c.NoContent(http.StatusNoContent)
}

type enrollInput struct {
	Course string `json:"course"`
	Batch  string `json:"batch"`
}

// POST /api/v1/participants/:id/enrollments  {"course": "..."} or {"batch": "..."}
func (a *API) enroll(c *echo.Context) error {
	ctx := a.sys(c)
	p, err := a.loadParticipant(ctx, pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	if !p.Enabled {
		return validationErr(c, "id", "The participant is deactivated.")
	}
	var in enrollInput
	if err := bind(c, &in); err != nil {
		return badBody(c, err)
	}
	in.Course, in.Batch = strings.TrimSpace(in.Course), strings.TrimSpace(in.Batch)
	if (in.Course == "") == (in.Batch == "") {
		return validationErr(c, "course", "Send exactly one of course or batch.")
	}
	doctype, field, target, table := "LMS Enrollment", "course", in.Course, "lms_enrollment"
	if in.Batch != "" {
		doctype, field, target, table = "LMS Batch Enrollment", "batch", in.Batch, "lms_batch_enrollment"
	}
	var already bool
	_ = a.P.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE member = $1 AND `+field+` = $2)`, p.ID, target).Scan(&already)
	if already {
		return c.JSON(http.StatusOK, map[string]any{"data": map[string]any{"type": field, "id": target}, "already_enrolled": true})
	}
	if _, err := a.P.Model.Insert(ctx, document.Doc{"doctype": doctype, "member": p.ID, field: target}); err != nil {
		return a.modelErr(c, err)
	}
	return c.JSON(http.StatusCreated, map[string]any{"data": map[string]any{"type": field, "id": target}})
}

// DELETE /api/v1/participants/:id/enrollments/:type/:target
func (a *API) unenroll(c *echo.Context) error {
	ctx := a.sys(c)
	p, err := a.loadParticipant(ctx, pathID(c))
	if err != nil {
		return err
	}
	if p == nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No participant with that id, email or username.")
	}
	doctype, field := "LMS Enrollment", "course"
	switch c.Param("type") {
	case "course":
	case "batch":
		doctype, field = "LMS Batch Enrollment", "batch"
	default:
		return jsonError(c, http.StatusNotFound, "not_found", "Enrollment type must be course or batch.")
	}
	var name string
	table := map[string]string{"course": "lms_enrollment", "batch": "lms_batch_enrollment"}[field]
	if err := a.P.Pool.QueryRow(ctx, `SELECT name FROM `+table+` WHERE member = $1 AND `+field+` = $2`, p.ID, c.Param("target")).Scan(&name); err != nil {
		return jsonError(c, http.StatusNotFound, "not_found", "The participant is not enrolled there.")
	}
	if err := a.P.Model.Delete(ctx, doctype, name); err != nil {
		return a.modelErr(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// modelErr turns model validation into a 422 the caller can act on.
func (a *API) modelErr(c *echo.Context, err error) error {
	var ce *compat.Error
	if errors.As(err, &ce) && ce.Status < 500 {
		msg := strings.Join(ce.Messages, " ")
		if msg == "" {
			msg = ce.Error()
		}
		info(c).errMsg = msg
		status := http.StatusUnprocessableEntity
		if ce.ExcType == "DuplicateEntryError" {
			status = http.StatusConflict
		}
		return c.JSON(status, map[string]any{"error": map[string]any{"code": "rejected", "message": stripTags(msg)}})
	}
	return err
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SendInvite is set by the community area to email a set-password link.
var SendInvite func(ctx context.Context, c *echo.Context, user string) (bool, error)
