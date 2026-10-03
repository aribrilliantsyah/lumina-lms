package assessment

import (
	"context"
	"strings"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// Ports of lms/lms/permissions.py "Authored content" onwards.

const (
	dtQuiz       = "LMS Quiz"
	dtAssignment = "LMS Assignment"
	dtExercise   = "LMS Programming Exercise"
	dtQuestion   = "LMS Question"

	dtQuizSubmission       = "LMS Quiz Submission"
	dtAssignmentSubmission = "LMS Assignment Submission"
	dtExerciseSubmission   = "LMS Programming Exercise Submission"
)

// assessmentDoctypes are the doctypes a placement can name.
var assessmentDoctypes = map[string]bool{dtQuiz: true, dtAssignment: true, dtExercise: true}

// submissionField maps a submission doctype to (assessment doctype, link field).
var submissionField = map[string][2]string{
	dtQuizSubmission:       {dtQuiz, "quiz"},
	dtAssignmentSubmission: {dtAssignment, "assignment"},
	dtExerciseSubmission:   {dtExercise, "exercise"},
}

// narrowedPTypes are the ptypes authorship narrows (NARROWED_PTYPES).
func narrowed(pt perm.PType) bool {
	return pt == perm.Write || pt == perm.Delete || pt == perm.Create
}

// readPType reports the ptypes that read an assessment (ASSESSMENT_READ_PTYPES).
func readPType(pt perm.PType) bool {
	return pt == perm.Read || pt == perm.Select || pt == perm.Print
}

type rules struct{ p *platform.Platform }

func (r rules) db(ctx context.Context) store.DB { return r.p.Model.DB(ctx) }

func (r rules) exists(ctx context.Context, sql string, args ...any) bool {
	var ok bool
	_ = r.db(ctx).QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}

func (r rules) strings(ctx context.Context, sql string, args ...any) []string {
	rows, err := r.db(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s *string
		if rows.Scan(&s) == nil && s != nil {
			out = append(out, *s)
		}
	}
	return out
}

// unrestricted: a site administrator or a Moderator (_is_unrestricted).
func (r rules) unrestricted(ctx context.Context, user string) bool {
	q := r.db(ctx)
	return access.IsSiteAdmin(ctx, q, user) || access.HasModeratorRole(ctx, q, user)
}

// storedAuthors returns the non-empty stored `authors` of a row.
func (r rules) storedAuthors(ctx context.Context, doctype, name string) []string {
	return r.strings(ctx, `SELECT author FROM lms_content_author
		WHERE parent = $1 AND parenttype = $2 AND parentfield = 'authors' AND coalesce(author, '') <> '' ORDER BY idx`, name, doctype)
}

// isContentAuthor: named in authors, or owner when nobody is named.
func (r rules) isContentAuthor(ctx context.Context, doctype, name, user string) bool {
	if authors := r.storedAuthors(ctx, doctype, name); len(authors) > 0 {
		for _, a := range authors {
			if a == user {
				return true
			}
		}
		return false
	}
	dt, err := r.p.Store.Meta(doctype)
	if err != nil {
		return false
	}
	var owner *string
	_ = r.db(ctx).QueryRow(ctx, "SELECT owner FROM "+store.QI(dt.Table())+" WHERE name = $1", name).Scan(&owner)
	return owner != nil && *owner == user
}

// authoredContentHasPermission is has_authored_content_permission (LMS Question).
func (r rules) authoredContentHasPermission(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if !narrowed(pt) {
		return true
	}
	if r.unrestricted(ctx, a.User) {
		return true
	}
	if doc == nil || doc.Bool("__islocal") || doc.Name() == "" {
		return true
	}
	return r.isContentAuthor(ctx, doc.Doctype(), doc.Name(), a.User)
}

// assessmentHasPermission is assessment_has_permission.
func (r rules) assessmentHasPermission(doctype string) perm.HasPermissionFn {
	return func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		if doc.Name() == "" || doc.Bool("__islocal") {
			return true
		}
		if readPType(pt) {
			return r.canAccess(ctx, doctype, doc.Name(), a.User)
		}
		return r.canAdminister(ctx, doctype, doc.Name(), a.User)
	}
}

// canAccess is can_access_assessment.
func (r rules) canAccess(ctx context.Context, doctype, name, user string) bool {
	return r.answer(ctx, doctype, name, user, true)
}

// canAdminister is can_administer_assessment.
func (r rules) canAdminister(ctx context.Context, doctype, name, user string) bool {
	return r.answer(ctx, doctype, name, user, false)
}

func (r rules) answer(ctx context.Context, doctype, name, user string, members bool) bool {
	if !assessmentDoctypes[doctype] || name == "" {
		return false
	}
	if ok, _ := r.p.Store.Exists(ctx, r.db(ctx), doctype, name); !ok {
		return false
	}
	if r.unrestricted(ctx, user) || r.isContentAuthor(ctx, doctype, name, user) {
		return true
	}
	return r.reachesThroughCourse(ctx, doctype, name, user, members) || r.reachesThroughBatch(ctx, doctype, name, user, members)
}

func (r rules) reachesThroughCourse(ctx context.Context, doctype, name, user string, members bool) bool {
	placements := r.coursePlacements(ctx, doctype, name)
	courses := map[string]bool{}
	for c := range placements {
		courses[c] = true
	}
	for c := range r.authorOnlyCourses(ctx, doctype, name) {
		courses[c] = true
	}
	if len(courses) == 0 {
		return false
	}
	if r.exists(ctx, `SELECT 1 FROM course_instructor ci JOIN lms_course p ON p.name = ci.parent
		WHERE ci.parenttype = 'LMS Course' AND ci.instructor = $1 AND ci.parent = ANY($2)`, user, keys(courses)) {
		return true
	}
	if !members || len(placements) == 0 {
		return false
	}
	pc := make([]string, 0, len(placements))
	for c := range placements {
		pc = append(pc, c)
	}
	enrolled := r.strings(ctx, `SELECT DISTINCT course FROM lms_enrollment WHERE member = $1 AND course = ANY($2)`, user, pc)
	for _, course := range enrolled {
		locked := access.LockedLessons(ctx, r.db(ctx), course, user)
		if len(locked) == 0 {
			return true
		}
		for lesson := range placements[course] {
			if lesson != "" && !locked[lesson] {
				return true
			}
		}
	}
	return false
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// coursePlacements: {course: {lesson}} of student-visible placements (+ quiz_id lessons).
func (r rules) coursePlacements(ctx context.Context, doctype, name string) map[string]map[string]bool {
	lessons := r.placementLessons(ctx, doctype, name, 0)
	if doctype == dtQuiz {
		lessons = append(lessons, r.strings(ctx, `SELECT name FROM course_lesson WHERE quiz_id = $1`, name)...)
	}
	out := map[string]map[string]bool{}
	for lesson, course := range r.resolveLessonCourses(ctx, lessons) {
		if out[course] == nil {
			out[course] = map[string]bool{}
		}
		out[course][lesson] = true
	}
	return out
}

func (r rules) authorOnlyCourses(ctx context.Context, doctype, name string) map[string]bool {
	out := map[string]bool{}
	for _, c := range r.resolveLessonCourses(ctx, r.placementLessons(ctx, doctype, name, 1)) {
		out[c] = true
	}
	if c := r.legacyStampCourse(ctx, doctype, name); c != "" {
		out[c] = true
	}
	return out
}

func (r rules) placementLessons(ctx context.Context, doctype, name string, instructorOnly int) []string {
	return r.strings(ctx, `SELECT parent FROM lms_lesson_assessment WHERE assessment_type = $1 AND assessment_name = $2
		AND parenttype = 'Course Lesson' AND coalesce(instructor_only, 0) = $3`, doctype, name, instructorOnly)
}

func (r rules) resolveLessonCourses(ctx context.Context, lessons []string) map[string]string {
	out := map[string]string{}
	if len(lessons) == 0 {
		return out
	}
	rows, err := r.db(ctx).Query(ctx, `SELECT l.name, ch.course FROM course_lesson l JOIN course_chapter ch ON ch.name = l.chapter
		WHERE l.name = ANY($1)`, lessons)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l string
		var c *string
		if rows.Scan(&l, &c) == nil && c != nil && *c != "" {
			out[l] = *c
		}
	}
	return out
}

// legacyStampCourse: the stamp's lesson course wins, else the stamped course.
func (r rules) legacyStampCourse(ctx context.Context, doctype, name string) string {
	var course, lesson *string
	switch doctype {
	case dtQuiz:
		_ = r.db(ctx).QueryRow(ctx, `SELECT course, lesson FROM lms_quiz WHERE name = $1`, name).Scan(&course, &lesson)
	case dtAssignment:
		_ = r.db(ctx).QueryRow(ctx, `SELECT course FROM lms_assignment WHERE name = $1`, name).Scan(&course)
	default:
		return ""
	}
	if lesson != nil && *lesson != "" {
		if c := access.ResolveLessonCourse(ctx, r.db(ctx), *lesson); c != "" {
			return c
		}
	}
	if course != nil {
		return *course
	}
	return ""
}

func (r rules) runningBatches(ctx context.Context, doctype, name string) []string {
	return r.strings(ctx, `SELECT a.parent FROM lms_assessment a JOIN lms_batch b ON b.name = a.parent
		WHERE a.assessment_type = $1 AND a.assessment_name = $2`, doctype, name)
}

func (r rules) reachesThroughBatch(ctx context.Context, doctype, name, user string, members bool) bool {
	batches := r.runningBatches(ctx, doctype, name)
	if len(batches) == 0 {
		return false
	}
	if r.exists(ctx, `SELECT 1 FROM course_instructor ci JOIN lms_batch p ON p.name = ci.parent
		WHERE ci.parenttype = 'LMS Batch' AND ci.instructor = $1 AND ci.parent = ANY($2)`, user, batches) {
		return true
	}
	if r.exists(ctx, `SELECT 1 FROM batch_course WHERE evaluator = $1 AND parenttype = 'LMS Batch' AND parent = ANY($2)`, user, batches) {
		return true
	}
	if !members {
		return false
	}
	return r.exists(ctx, `SELECT 1 FROM lms_batch_enrollment WHERE batch = ANY($1) AND member = $2`, batches, user)
}

// --- SQL halves --------------------------------------------------------------

// reach renders _assessment_reach_condition against table reference tbl
// (e.g. `"lms_quiz"` or an alias).
func reach(doctype, tbl, user string, members bool) sq.Sqlizer {
	col := func(c string) string { return tbl + `."` + c + `"` }
	taughtCourses := `SELECT ci.parent FROM course_instructor ci JOIN lms_course tp ON tp.name = ci.parent
		WHERE ci.instructor = ? AND ci.parenttype = 'LMS Course'`
	enrolled := `SELECT e.course FROM lms_enrollment e WHERE e.member = ?`
	placed := func(courses string, studentOnly bool) string {
		s := `SELECT la.assessment_name FROM lms_lesson_assessment la
			JOIN course_lesson cl ON cl.name = la.parent JOIN course_chapter cc ON cc.name = cl.chapter
			WHERE la.parenttype = 'Course Lesson' AND la.assessment_type = ? AND cc.course IN (` + courses + `)`
		if studentOnly {
			s += ` AND coalesce(la.instructor_only, 0) = 0`
		}
		return col("name") + " IN (" + s + ")"
	}
	byQuizID := func(courses string) string {
		return col("name") + ` IN (SELECT cl.quiz_id FROM course_lesson cl JOIN course_chapter cc ON cc.name = cl.chapter
			WHERE cl.quiz_id IS NOT NULL AND cc.course IN (` + courses + `))`
	}
	conds := sq.Or{
		sq.Expr(col("name")+` IN (SELECT ca.parent FROM lms_content_author ca WHERE ca.parenttype = ? AND ca.parentfield = 'authors' AND ca.author = ?)
			OR (`+col("name")+` NOT IN (SELECT ca.parent FROM lms_content_author ca WHERE ca.parenttype = ? AND ca.parentfield = 'authors' AND coalesce(ca.author, '') <> '')
			AND `+col("owner")+` = ?)`, doctype, user, doctype, user),
		sq.Expr(placed(taughtCourses, false), doctype, user),
	}
	if doctype == dtQuiz {
		conds = append(conds, sq.Expr(byQuizID(taughtCourses), user))
		conds = append(conds, sq.Expr(`coalesce((SELECT cc.course FROM course_lesson cl JOIN course_chapter cc ON cc.name = cl.chapter
			WHERE cl.name = `+col("lesson")+`), `+col("course")+`) IN (`+taughtCourses+`)`, user))
	}
	if doctype == dtAssignment {
		conds = append(conds, sq.Expr(col("course")+` IN (`+taughtCourses+`)`, user))
	}
	if members {
		conds = append(conds, sq.Expr(placed(enrolled, true), doctype, user))
		if doctype == dtQuiz {
			conds = append(conds, sq.Expr(byQuizID(enrolled), user))
		}
	}
	batchReach := `la.parent IN (SELECT ci.parent FROM course_instructor ci JOIN lms_batch tb ON tb.name = ci.parent
			WHERE ci.instructor = ? AND ci.parenttype = 'LMS Batch')
		OR la.parent IN (SELECT bc.parent FROM batch_course bc WHERE bc.evaluator = ? AND bc.parenttype = 'LMS Batch')`
	args := []any{doctype, user, user}
	if members {
		batchReach += ` OR la.parent IN (SELECT be.batch FROM lms_batch_enrollment be WHERE be.member = ?)`
		args = append(args, user)
	}
	conds = append(conds, sq.Expr(col("name")+` IN (SELECT la.assessment_name FROM lms_assessment la JOIN lms_batch b ON b.name = la.parent
		WHERE la.assessment_type = ? AND (`+batchReach+`))`, args...))
	return conds
}

// assessmentQueryCondition is _assessment_query_conditions.
func (r rules) assessmentQueryCondition(doctype string) perm.QueryConditionFn {
	return func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if r.unrestricted(ctx, a.User) {
			return nil, nil
		}
		return reach(doctype, store.QI(schema.TableName(doctype)), a.User, true), nil
	}
}

// administrable renders administrable_assessment_names as a subquery.
func administrable(doctype, user string) (string, []any, error) {
	cond, args, err := reach(doctype, "adm", user, false).ToSql()
	if err != nil {
		return "", nil, err
	}
	return "SELECT adm.name FROM " + store.QI(schema.TableName(doctype)) + " adm WHERE " + cond, args, nil
}

// submissionQueryCondition is _assessment_submission_query_conditions.
func (r rules) submissionQueryCondition(doctype string) perm.QueryConditionFn {
	return func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if r.unrestricted(ctx, a.User) {
			return nil, nil
		}
		m := submissionField[doctype]
		sub, args, err := administrable(m[0], a.User)
		if err != nil {
			return nil, err
		}
		tbl := store.QI(schema.TableName(doctype))
		return sq.Expr("("+tbl+`."member" = ? OR `+tbl+`."`+m[1]+`" IN (`+sub+"))", append([]any{a.User}, args...)...), nil
	}
}

// submissionHasPermission is assessment_submission_has_permission.
func (r rules) submissionHasPermission(doctype string) perm.HasPermissionFn {
	return func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		if doc == nil || doc.Bool("__islocal") || doc.Name() == "" {
			return true
		}
		if r.unrestricted(ctx, a.User) {
			return true
		}
		m := submissionField[doctype]
		var member, stored *string
		err := r.db(ctx).QueryRow(ctx, "SELECT member, "+store.QI(m[1])+" FROM "+store.QI(schema.TableName(doctype))+" WHERE name = $1", doc.Name()).Scan(&member, &stored)
		if err != nil {
			return false
		}
		if member != nil && *member == a.User && doc.Str("member") == a.User {
			return true
		}
		if stored == nil || *stored == "" {
			return false
		}
		names := []string{*stored}
		if moved := doc.Str(m[1]); moved != "" && moved != *stored {
			names = append(names, moved)
		}
		for _, n := range names {
			if !r.canAdminister(ctx, m[0], n, a.User) {
				return false
			}
		}
		return true
	}
}

func (r rules) register() {
	pe := r.p.Perm
	for dt := range assessmentDoctypes {
		pe.RegisterHasPermission(dt, r.assessmentHasPermission(dt))
		pe.RegisterQueryCondition(dt, r.assessmentQueryCondition(dt))
	}
	pe.RegisterHasPermission(dtQuestion, r.authoredContentHasPermission)
	for dt := range submissionField {
		pe.RegisterHasPermission(dt, r.submissionHasPermission(dt))
		pe.RegisterQueryCondition(dt, r.submissionQueryCondition(dt))
	}
}

var _ = strings.TrimSpace
