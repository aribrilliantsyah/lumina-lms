package course

import (
	"context"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/store"
)

// privilegedRoles is utils.PRIVILEGED_ROLES.
var privilegedRoles = []string{"Moderator", "Course Creator", "Batch Evaluator", "System Manager"}

// enrollmentIdentityFields is lms_enrollment.IDENTITY_FIELDS.
var enrollmentIdentityFields = []string{"course", "member", "enrollment_from_batch"}

var cardGradients = []string{"Red", "Blue", "Green", "Yellow", "Orange", "Pink", "Amber", "Violet", "Cyan", "Teal", "Gray", "Purple"}

func cannotChangeConstant(format string, a ...any) error {
	e := compat.Validation(format, a...)
	e.ExcType = "CannotChangeConstantError"
	return e
}

func registerControllers(p *platform.Platform, f *files.Files) {
	p.Hooks.On("LMS Course", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if hc.Doc.Str("name") == "" {
			name, err := generateSlug(hc.Ctx, p, hc.Doc.Str("title"), "LMS Course")
			if err != nil {
				return err
			}
			hc.Doc["name"] = name
		}
		return nil
	})
	p.Hooks.On("LMS Course", hooks.Validate, func(hc *hooks.Ctx) error { return validateCourse(hc, p, f) })
	p.Hooks.On("LMS Course", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		if hc.Old != nil && !hc.Doc.Bool("upcoming") && hc.Old.Bool("upcoming") {
			return sendEmailToInterestedUsers(hc.Ctx, p, hc.Doc)
		}
		return nil
	})

	p.Hooks.On("LMS Enrollment", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if err := validateDuplicateEnrollment(hc); err != nil {
			return err
		}
		if err := validateEnrollmentEligibility(hc); err != nil {
			return err
		}
		if m := hc.Doc.Str("member"); m != "" {
			hc.Doc["owner"] = m
		}
		// Frappe Float columns are NOT NULL DEFAULT 0.
		if hc.Doc["progress"] == nil {
			hc.Doc["progress"] = 0
		}
		return nil
	})
	p.Hooks.On("LMS Enrollment", hooks.Validate, func(hc *hooks.Ctx) error {
		if err := validateIdentityUnchanged(hc, enrollmentIdentityFields); err != nil {
			return err
		}
		enforceServerManagedFields(hc)
		return nil
	})
	p.Hooks.On("LMS Enrollment", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		return updateProgramProgress(hc.Ctx, hc.Tx, hc.Doc.Str("member"))
	})
	p.Hooks.On("LMS Enrollment", hooks.AfterInsert, func(hc *hooks.Ctx) error {
		if hc.Doc.Str("member_type") == "Student" {
			return updateCourseEnrollments(hc.Ctx, hc.Tx, hc.Doc.Str("course"), 1)
		}
		return nil
	})
	p.Hooks.On("LMS Enrollment", hooks.AfterDelete, func(hc *hooks.Ctx) error {
		if hc.Doc.Str("member_type") == "Student" {
			return updateCourseEnrollments(hc.Ctx, hc.Tx, hc.Doc.Str("course"), -1)
		}
		return nil
	})

	p.Hooks.On("LMS Course Review", hooks.Validate, func(hc *hooks.Ctx) error {
		owner := docOwner(hc)
		if !exists(hc.Ctx, hc.Tx, `SELECT 1 FROM lms_enrollment WHERE course = $1 AND member = $2`, hc.Doc.Str("course"), owner) {
			return compat.Validation("You must be enrolled in the course to submit a review")
		}
		if exists(hc.Ctx, hc.Tx, `SELECT 1 FROM lms_course_review WHERE course = $1 AND owner = $2`, hc.Doc.Str("course"), owner) {
			return compat.Validation("You have already reviewed this course")
		}
		return nil
	})

	p.Hooks.On("LMS Course Mentor Mapping", hooks.Validate, func(hc *hooks.Ctx) error {
		if exists(hc.Ctx, hc.Tx, `SELECT 1 FROM lms_course_mentor_mapping WHERE course IS NOT DISTINCT FROM $1 AND mentor IS NOT DISTINCT FROM $2`,
			nilIfEmpty(hc.Doc.Str("course")), nilIfEmpty(hc.Doc.Str("mentor"))) {
			return compat.Validation("%s is already a mentor for course %s", hc.Doc.Str("mentor_name"), hc.Doc.Str("course"))
		}
		return nil
	})
}

// ensureEnrollmentUniqueConstraint ports enrollment_constraints._constrain for
// LMS Enrollment: (course, member) unique at the database, the backstop for any
// writer that bypasses the controller's locked duplicate check. On dirty data
// it reports the failure instead of pretending.
func ensureEnrollmentUniqueConstraint(p *platform.Platform) {
	if p.Pool == nil {
		return
	}
	ctx := context.Background()
	if !tableExists(ctx, p.Pool, "lms_enrollment") {
		return
	}
	if _, err := p.Pool.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS unique_course_member ON lms_enrollment (course, member)`); err != nil {
		slog.Error("could not add unique (course, member) index on LMS Enrollment", "err", err)
	}
}

// shareMissingEnrollments ports patches/v2_0/share_enrollment.py. Frappe gave the
// member of a legacy enrollment (one created by someone else) a DocShare so their
// if_owner grant reached it; this port has no DocShare, so the member becomes the
// owner, which is what before_insert does for every new row. Members without a
// User row are skipped. Runs under a table lock so overlapping runs serialise.
func shareMissingEnrollments(ctx context.Context, p *platform.Platform) (int64, error) {
	var n int64
	err := p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE lms_enrollment IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE lms_enrollment e SET owner = e.member
			FROM "user" u WHERE u.name = e.member AND coalesce(e.owner, '') <> e.member`)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func docOwner(hc *hooks.Ctx) string {
	if o := hc.Doc.Str("owner"); o != "" {
		return o
	}
	return hc.Actor.User
}

// generateSlug ports utils.generate_slug / slugify (suffixes start at -2).
func generateSlug(ctx context.Context, p *platform.Platform, title, doctype string) (string, error) {
	dt, err := p.Store.Meta(doctype)
	if err != nil {
		return "", err
	}
	slug := store.Slugify(title)
	used, err := pluck(ctx, db(ctx, p), `SELECT name FROM `+store.QI(dt.Table())+` WHERE name = $1 OR name LIKE $2`, slug, slug+"-%")
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, u := range used {
		taken[u] = true
	}
	if !taken[slug] {
		return slug, nil
	}
	for n := 2; ; n++ {
		cand := slug + "-" + strconv.Itoa(n)
		if !taken[cand] {
			return cand, nil
		}
	}
}

// validateCourse ports LMSCourse.validate.
func validateCourse(hc *hooks.Ctx, p *platform.Platform, f *files.Files) error {
	d := hc.Doc
	if d.Bool("published") {
		if hc.IsNew || (hc.Old != nil && !hc.Old.Bool("published")) || d.Str("published_on") == "" {
			d["published_on"] = time.Now().Format("2006-01-02")
		}
		d["status"] = "Approved"
	}
	if hc.IsNew && len(d.Children("instructors")) == 0 {
		d["instructors"] = []document.Doc{{"instructor": docOwner(hc)}}
	}
	if d.Bool("enable_certification") && d.Bool("paid_certificate") {
		return compat.Validation("A course cannot have both paid certificate and certificate of completion.")
	}
	if d.Bool("paid_certificate") && d.Str("evaluator") == "" {
		return compat.Validation("Evaluator is required for paid certificates.")
	}
	if d.Bool("paid_certificate") && d.Str("timezone") == "" {
		return compat.Validation("Timezone is required for paid certificates.")
	}
	priceMissing := int64(d.Float("course_price")) <= 0 || d.Str("currency") == ""
	if d.Bool("paid_course") && priceMissing {
		return compat.Validation("Amount and currency are required for paid courses.")
	}
	if d.Bool("paid_certificate") && priceMissing {
		return compat.Validation("Amount and currency are required for paid certificates.")
	}
	if err := validateAttachableFile(hc, "image", "Preview Image"); err != nil {
		return err
	}
	img, err := validateImage(hc.Ctx, p, f, hc.Tx, hc.Actor.User, d.Str("image"))
	if err != nil {
		return err
	}
	if img != "" {
		d["image"] = img
	}
	if d.Str("image") == "" && d.Str("card_gradient") == "" {
		d["card_gradient"] = cardGradients[rand.IntN(len(cardGradients))]
	}
	return nil
}

// validateAttachableFile ports utils.validate_attachable_file.
func validateAttachableFile(hc *hooks.Ctx, field, label string) error {
	url := hc.Doc.Str(field)
	if !strings.HasPrefix(url, "/private/") {
		return nil
	}
	if hc.Old != nil && hc.Old.Str(field) == url {
		return nil
	}
	user := hc.Actor.User
	rows, err := queryMaps(hc.Ctx, hc.Tx, `SELECT coalesce(attached_to_doctype,'') AS dt, coalesce(attached_to_name,'') AS dn, owner FROM file WHERE file_url = $1`, url)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.Str("dt") == hc.Doc.Doctype() && r.Str("dn") == hc.Doc.Name() && r.Str("dt") != "" {
			return nil
		}
	}
	for _, r := range rows {
		if r.Str("dt") == "" && r.Str("dn") == "" && r.Str("owner") == user && user != "Guest" {
			return nil
		}
	}
	return compat.Permission("Please upload the file for %s again. Only a file you uploaded can be attached.", label)
}

// validateImage ports utils.validate_image: the session user's own private
// upload becomes public; anyone else's file stays as it is. Returns the new
// path ("" when unchanged).
func validateImage(ctx context.Context, p *platform.Platform, f *files.Files, q store.DB, user, path string) (string, error) {
	if path == "" || !strings.Contains(path, "/private") {
		return "", nil
	}
	own, err := pluck(ctx, q, `SELECT name FROM file WHERE file_url = $1 AND owner = $2`, path, user)
	if err != nil || len(own) == 0 {
		return "", err
	}
	public := strings.Replace(path, "/private", "", 1)
	if src, dst := f.PathFor(path), f.PathFor(public); src != "" && dst != "" {
		if _, err := os.Stat(src); err == nil {
			_ = os.MkdirAll(filepath.Dir(dst), 0o755)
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

func validateDuplicateEnrollment(hc *hooks.Ctx) error {
	// Lock the course row first so two concurrent enrolments cannot both read "absent".
	if _, err := hc.Tx.Exec(hc.Ctx, `SELECT name FROM lms_course WHERE name = $1 FOR UPDATE`, hc.Doc.Str("course")); err != nil {
		return err
	}
	if exists(hc.Ctx, hc.Tx, `SELECT 1 FROM lms_enrollment WHERE course = $1 AND member = $2 AND name IS DISTINCT FROM $3`,
		hc.Doc.Str("course"), hc.Doc.Str("member"), nilIfEmpty(hc.Doc.Str("name"))) {
		return compat.Validation("Student is already enrolled in this course.")
	}
	return nil
}

func isEnrollmentAdmin(a actor.Actor) bool {
	return a.HasAnyRole("Moderator", "Course Creator", "Batch Evaluator")
}

func validateEnrollmentEligibility(hc *hooks.Ctx) error {
	ctx, q, d := hc.Ctx, hc.Tx, hc.Doc
	course, err := queryMap(ctx, q, `SELECT published, disable_self_learning, paid_course FROM lms_course WHERE name = $1`, d.Str("course"))
	if err != nil {
		return err
	}
	if course == nil {
		course = document.Doc{}
	}
	admin := isEnrollmentAdmin(hc.Actor)
	if course.Bool("disable_self_learning") && !admin {
		return compat.Validation("You cannot enroll in this course as self-learning is disabled. Please contact the Administrator.")
	}
	if batch := d.Str("enrollment_from_batch"); batch != "" {
		if !exists(ctx, q, `SELECT 1 FROM batch_course WHERE parent = $1 AND course = $2`, batch, d.Str("course")) {
			return compat.Validation("This batch is not associated with this course.")
		}
		if exists(ctx, q, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, d.Str("member")) {
			return nil
		}
	}
	if !course.Bool("published") && !admin {
		return compat.Validation("You cannot enroll in an unpublished course.")
	}
	if course.Bool("paid_course") && !admin {
		if !exists(ctx, q, `SELECT 1 FROM lms_payment WHERE payment_for_document_type = 'LMS Course' AND payment_for_document = $1 AND member = $2 AND payment_received = 1`,
			d.Str("course"), d.Str("member")) {
			return compat.Validation("You need to complete the payment for this course before enrolling.")
		}
	}
	return nil
}

// validateIdentityUnchanged ports lms_enrollment.validate_identity_unchanged.
func validateIdentityUnchanged(hc *hooks.Ctx, fields []string) error {
	if hc.IsNew || hc.Old == nil {
		return nil
	}
	for _, f := range fields {
		stored, attempted := hc.Old.Str(f), hc.Doc.Str(f)
		if stored != attempted {
			return cannotChangeConstant("%s: %s cannot be changed from %s to %s after enrollment.",
				hc.Doc.Name(), fieldLabel(f), pyStr(stored), pyStr(attempted))
		}
	}
	return nil
}

func fieldLabel(f string) string {
	switch f {
	case "course":
		return "Course"
	case "member":
		return "Member"
	case "enrollment_from_batch":
		return "Enrollment From Batch"
	}
	return f
}

func pyStr(s string) string {
	if s == "" {
		return "None"
	}
	return s
}

// enforceServerManagedFields reverts progress / purchased_certificate for non-staff.
func enforceServerManagedFields(hc *hooks.Ctx) {
	if hc.Actor.HasAnyRole(privilegedRoles...) {
		return
	}
	if hc.Old == nil {
		hc.Doc["progress"] = 0
		hc.Doc["purchased_certificate"] = 0
		return
	}
	hc.Doc["progress"] = hc.Old["progress"]
	hc.Doc["purchased_certificate"] = hc.Old["purchased_certificate"]
}

func updateCourseEnrollments(ctx context.Context, q store.DB, course string, delta int) error {
	_, err := q.Exec(ctx, `UPDATE lms_course SET enrollments = coalesce(enrollments, 0) + $2 WHERE name = $1`, course, delta)
	return err
}

// updateProgramProgress ports lms_enrollment.update_program_progress.
func updateProgramProgress(ctx context.Context, q store.DB, member string) error {
	rows, err := queryMaps(ctx, q, `SELECT name, parent FROM lms_program_member WHERE member = $1`, member)
	if err != nil {
		return err
	}
	for _, r := range rows {
		courses, err := pluck(ctx, q, `SELECT course FROM lms_program_course WHERE parent = $1`, r.Str("parent"))
		if err != nil {
			return err
		}
		if len(courses) == 0 {
			continue
		}
		total := 0.0
		for _, c := range courses {
			var v *float64
			_ = q.QueryRow(ctx, `SELECT progress FROM lms_enrollment WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, c, member).Scan(&v)
			if v != nil {
				total += *v
			}
		}
		if _, err := q.Exec(ctx, `UPDATE lms_program_member SET progress = $2 WHERE name = $1`, r.Str("name"), math.Ceil(total/float64(len(courses)))); err != nil {
			return err
		}
	}
	return nil
}
