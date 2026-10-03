// Package access ports the shared course/lesson/batch access rules of
// lms/lms/permissions.py and lms/lms/utils.py. Every domain uses these, so
// keep the semantics identical to Python.
package access

import (
	"context"

	"lms/internal/actor"
	"lms/internal/store"
)

// IsSiteAdmin: Administrator or System Manager.
func IsSiteAdmin(ctx context.Context, q store.DB, user string) bool {
	if user == "Administrator" {
		return true
	}
	return hasRole(ctx, q, user, "System Manager")
}

// HasModeratorRole: user has Moderator.
func HasModeratorRole(ctx context.Context, q store.DB, user string) bool {
	return hasRole(ctx, q, user, "Moderator")
}

// HasInstructorRole: user has Course Creator.
func HasInstructorRole(ctx context.Context, q store.DB, user string) bool {
	return hasRole(ctx, q, user, "Course Creator")
}

// HasEvaluatorRole: user has Batch Evaluator.
func HasEvaluatorRole(ctx context.Context, q store.DB, user string) bool {
	return hasRole(ctx, q, user, "Batch Evaluator")
}

func hasRole(ctx context.Context, q store.DB, user, role string) bool {
	if user == "" || user == "Guest" {
		return false
	}
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM has_role WHERE parent = $1 AND parenttype = 'User' AND role = $2)`, user, role).Scan(&ok)
	return ok
}

// ModeratorsAmong returns the subset of users with Moderator.
func ModeratorsAmong(ctx context.Context, q store.DB, users []string) map[string]bool {
	out := map[string]bool{}
	if len(users) == 0 {
		return out
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT parent FROM has_role WHERE parenttype = 'User' AND role = 'Moderator' AND parent = ANY($1)`, users)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		if rows.Scan(&u) == nil {
			out[u] = true
		}
	}
	return out
}

func exists(ctx context.Context, q store.DB, sql string, args ...any) bool {
	var ok bool
	_ = q.QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}

// CanModifyCourse (utils.can_modify_course): Moderator or course instructor row.
// Note: like Python, a System Manager without Moderator is NOT included here;
// use CanAuthorCourse for the site-admin-inclusive rule.
func CanModifyCourse(ctx context.Context, q store.DB, course, user string) bool {
	if HasModeratorRole(ctx, q, user) {
		return true
	}
	return exists(ctx, q, `SELECT 1 FROM course_instructor WHERE parenttype = 'LMS Course' AND parent = $1 AND instructor = $2`, course, user)
}

// CanModifyBatch (utils.can_modify_batch).
func CanModifyBatch(ctx context.Context, q store.DB, batch, user string) bool {
	if HasModeratorRole(ctx, q, user) {
		return true
	}
	return exists(ctx, q, `SELECT 1 FROM course_instructor WHERE parenttype = 'LMS Batch' AND parent = $1 AND instructor = $2`, batch, user)
}

// CanAuthorCourse (permissions.can_author_course).
func CanAuthorCourse(ctx context.Context, q store.DB, course, user string) bool {
	if course == "" {
		return false
	}
	if IsSiteAdmin(ctx, q, user) {
		return true
	}
	return CanModifyCourse(ctx, q, course, user)
}

// Membership is an LMS Enrollment row.
type Membership struct {
	Name, CurrentLesson, Member, Course, Certificate string
	Progress                                         float64
	PurchasedCertificate                             bool
}

// GetMembership (utils.get_membership); nil when not enrolled.
func GetMembership(ctx context.Context, q store.DB, course, member string) *Membership {
	m := &Membership{}
	var cur, cert *string
	var prog *float64
	var pc *int16
	err := q.QueryRow(ctx, `SELECT name, current_lesson, progress, member, course, purchased_certificate, certificate
		FROM lms_enrollment WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, course, member).
		Scan(&m.Name, &cur, &prog, &m.Member, &m.Course, &pc, &cert)
	if err != nil {
		return nil
	}
	if cur != nil {
		m.CurrentLesson = *cur
	}
	if cert != nil {
		m.Certificate = *cert
	}
	if prog != nil {
		m.Progress = *prog
	}
	m.PurchasedCertificate = pc != nil && *pc != 0
	return m
}

// GuestAccessAllowed (utils.guest_access_allowed).
func GuestAccessAllowed(ctx context.Context, st *store.Store, q store.DB, user string) bool {
	if user != "Guest" && user != "" {
		return true
	}
	v, _ := st.SingleValue(ctx, q, "LMS Settings", "allow_guest_access")
	return toBool(v)
}

func toBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x == "1" || x == "true"
	}
	return false
}

// CanAccessCourse (permissions.can_access_course).
func CanAccessCourse(ctx context.Context, q store.DB, course, user string) bool {
	if course == "" {
		return false
	}
	var published *int16
	if err := q.QueryRow(ctx, `SELECT published FROM lms_course WHERE name = $1`, course).Scan(&published); err != nil {
		return false
	}
	if published != nil && *published != 0 {
		return true
	}
	if CanAuthorCourse(ctx, q, course, user) {
		return true
	}
	return GetMembership(ctx, q, course, user) != nil
}

// CanAuthorBatch (permissions.can_author_batch).
func CanAuthorBatch(ctx context.Context, q store.DB, batch, user string) bool {
	if IsSiteAdmin(ctx, q, user) || HasModeratorRole(ctx, q, user) {
		return true
	}
	if batch == "" || !exists(ctx, q, `SELECT 1 FROM lms_batch WHERE name = $1`, batch) {
		return false
	}
	return exists(ctx, q, `SELECT 1 FROM course_instructor WHERE parenttype = 'LMS Batch' AND parent = $1 AND instructor = $2`, batch, user) ||
		exists(ctx, q, `SELECT 1 FROM batch_course WHERE parenttype = 'LMS Batch' AND parent = $1 AND evaluator = $2`, batch, user)
}

// ResolveLessonCourse returns the course of a lesson through its chapter ("" if none).
func ResolveLessonCourse(ctx context.Context, q store.DB, lesson string) string {
	if lesson == "" {
		return ""
	}
	var course *string
	_ = q.QueryRow(ctx, `SELECT ch.course FROM course_lesson l JOIN course_chapter ch ON ch.name = l.chapter WHERE l.name = $1`, lesson).Scan(&course)
	if course == nil {
		return ""
	}
	return *course
}

// ResolveLessonAccess returns (isInstructor, canAccess) for a lesson
// (permissions.resolve_lesson_access).
func ResolveLessonAccess(ctx context.Context, st *store.Store, q store.DB, lesson, user string) (bool, bool) {
	if lesson == "" {
		return false, false
	}
	var course *string
	var preview *int16
	if err := q.QueryRow(ctx, `SELECT course, include_in_preview FROM course_lesson WHERE name = $1`, lesson).Scan(&course, &preview); err != nil {
		return false, false
	}
	c := ""
	if course != nil {
		c = *course
	}
	if CanModifyCourse(ctx, q, c, user) {
		return true, true
	}
	if GetMembership(ctx, q, c, user) != nil {
		return false, true
	}
	if preview != nil && *preview != 0 {
		var published *int16
		_ = q.QueryRow(ctx, `SELECT published FROM lms_course WHERE name = $1`, c).Scan(&published)
		if published != nil && *published != 0 && GuestAccessAllowed(ctx, st, q, user) {
			return false, true
		}
	}
	return false, false
}

// CanAccessLesson (permissions.can_access_lesson).
func CanAccessLesson(ctx context.Context, st *store.Store, q store.DB, lesson, user string, instructorOnly bool) bool {
	inst, acc := ResolveLessonAccess(ctx, st, q, lesson, user)
	if instructorOnly {
		return inst
	}
	return acc
}

// CoursesAuthoredBy returns the subset of courses user may author.
func CoursesAuthoredBy(ctx context.Context, q store.DB, user string, courses []string) map[string]bool {
	out := map[string]bool{}
	if user == "" || len(courses) == 0 {
		return out
	}
	if user == "Administrator" || HasModeratorRole(ctx, q, user) {
		for _, c := range courses {
			if c != "" {
				out[c] = true
			}
		}
		return out
	}
	rows, err := q.Query(ctx, `SELECT parent FROM course_instructor WHERE parenttype = 'LMS Course' AND instructor = $1 AND parent = ANY($2)`, user, courses)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			out[c] = true
		}
	}
	return out
}

// LessonRow is one lesson in course order.
type LessonRow struct {
	Name, Chapter       string
	ChapterIdx, LessIdx int
}

// OrderedLessonRows returns lessons of a course in (chapter idx, lesson idx) order.
func OrderedLessonRows(ctx context.Context, q store.DB, course string) []LessonRow {
	rows, err := q.Query(ctx, `SELECT cl.name, cr.chapter, cr.idx, lr.idx
		FROM chapter_reference cr
		JOIN course_chapter ch ON ch.name = cr.chapter
		JOIN lesson_reference lr ON lr.parent = ch.name
		JOIN course_lesson cl ON cl.name = lr.lesson
		WHERE cr.parent = $1
		ORDER BY cr.idx, lr.idx`, course)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LessonRow
	for rows.Next() {
		var r LessonRow
		var ci, li int64
		if rows.Scan(&r.Name, &r.Chapter, &ci, &li) == nil {
			r.ChapterIdx, r.LessIdx = int(ci), int(li)
			out = append(out, r)
		}
	}
	return out
}

// CompletedLessons returns completed lesson names of user in course among rows.
func CompletedLessons(ctx context.Context, q store.DB, course, user string, rows []LessonRow) map[string]bool {
	out := map[string]bool{}
	if user == "" || user == "Guest" || len(rows) == 0 {
		return out
	}
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	rs, err := q.Query(ctx, `SELECT lesson FROM lms_course_progress WHERE course = $1 AND member = $2 AND status = 'Complete' AND lesson = ANY($3)`, course, user, names)
	if err != nil {
		return out
	}
	defer rs.Close()
	for rs.Next() {
		var l string
		if rs.Scan(&l) == nil {
			out[l] = true
		}
	}
	return out
}

// ComputeLockedLessons (utils.compute_locked_lessons).
func ComputeLockedLessons(ordered []string, completed map[string]bool) map[string]bool {
	locked := map[string]bool{}
	seen := map[string]bool{}
	past := false
	for _, n := range ordered {
		if seen[n] {
			continue
		}
		seen[n] = true
		if completed[n] {
			continue
		}
		if past {
			locked[n] = true
		} else {
			past = true
		}
	}
	return locked
}

// EnforcesLessonCompletion (permissions.enforces_lesson_completion).
func EnforcesLessonCompletion(ctx context.Context, q store.DB, course, user string) bool {
	if course == "" {
		return false
	}
	var enf *int16
	if err := q.QueryRow(ctx, `SELECT enforce_lesson_completion FROM lms_course WHERE name = $1`, course).Scan(&enf); err != nil || enf == nil || *enf == 0 {
		return false
	}
	if CanModifyCourse(ctx, q, course, user) {
		return false
	}
	return GetMembership(ctx, q, course, user) != nil
}

// LockState returns (locked, ordered names, completed).
func LockState(ctx context.Context, q store.DB, course, user string) (map[string]bool, []string, map[string]bool) {
	if !EnforcesLessonCompletion(ctx, q, course, user) {
		return map[string]bool{}, nil, map[string]bool{}
	}
	rows := OrderedLessonRows(ctx, q, course)
	completed := CompletedLessons(ctx, q, course, user, rows)
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	return ComputeLockedLessons(names, completed), names, completed
}

// LessonGate returns (locked, resume lesson).
func LessonGate(ctx context.Context, q store.DB, course, user string) (map[string]bool, string) {
	locked, names, completed := LockState(ctx, q, course, user)
	if len(names) == 0 {
		return locked, ""
	}
	resume := ""
	for _, n := range names {
		if !completed[n] {
			resume = n
			break
		}
	}
	if resume == "" {
		resume = names[0]
	}
	if m := GetMembership(ctx, q, course, user); m != nil && m.CurrentLesson != "" && !locked[m.CurrentLesson] {
		resume = m.CurrentLesson
	}
	return locked, resume
}

// LockedLessons returns lessons user may not open yet.
func LockedLessons(ctx context.Context, q store.DB, course, user string) map[string]bool {
	l, _, _ := LockState(ctx, q, course, user)
	return l
}

// UserOf is a tiny helper returning the actor's user.
func UserOf(ctx context.Context) string { return actor.From(ctx).User }
