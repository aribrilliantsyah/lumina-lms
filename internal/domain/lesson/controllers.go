package lesson

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"strconv"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// privilegedRoles is utils.PRIVILEGED_ROLES.
var privilegedRoles = []string{"Moderator", "Course Creator", "Batch Evaluator", "System Manager"}

func registerControllers(p *platform.Platform) {
	// Course Chapter.on_update: refresh LMS Course.lessons.
	p.Hooks.On("Course Chapter", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		course := hc.Doc.Str("course")
		if course == "" {
			return nil
		}
		_, err := hc.Tx.Exec(hc.Ctx, `UPDATE lms_course SET lessons = $2 WHERE name = $1`, course, lessonCount(hc.Ctx, hc.Tx, course))
		return err
	})

	p.Hooks.On("Course Lesson", hooks.Validate, func(hc *hooks.Ctx) error {
		// Frappe re-runs fetch_from on every save, so the course mirror snaps to the
		// chapter's current course even when the chapter link itself is unchanged.
		if ch := hc.Doc.Str("chapter"); ch != "" {
			if c := chapterCourse(hc.Ctx, hc.Tx, ch); c != "" {
				hc.Doc["course"] = c
			}
		}
		hc.Doc["content"] = sanitizeEditorJS(hc.Doc["content"])
		hc.Doc["instructor_content"] = sanitizeEditorJS(hc.Doc["instructor_content"])
		hc.Doc["assessments"] = lessonAssessmentRows(hc.Ctx, hc.Tx, hc.Doc.Str("body"), hc.Doc.Str("content"), hc.Doc.Str("instructor_content"))
		return nil
	})
	p.Hooks.On("Course Lesson", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		return validateQuizID(hc.Ctx, hc.Tx, hc.Doc)
	})
	p.Hooks.On("Course Lesson", hooks.AfterInsert, func(hc *hooks.Ctx) error {
		enqueueProgressRecalculation(p, hc.Ctx, hc.Tx, hc.Doc)
		return nil
	})
	p.Hooks.On("Course Lesson", hooks.OnTrash, func(hc *hooks.Ctx) error {
		return cleanupLessonBackreferences(hc.Ctx, p, hc.Tx, hc.Doc.Name())
	})
	p.Hooks.On("Course Lesson", hooks.AfterDelete, func(hc *hooks.Ctx) error {
		enqueueProgressRecalculation(p, hc.Ctx, hc.Tx, hc.Doc)
		return nil
	})

	// LMS Course Progress.
	p.Hooks.On("LMS Course Progress", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if err := enforceMemberOwnership(hc); err != nil {
			return err
		}
		member, lesson := hc.Doc.Str("member"), hc.Doc.Str("lesson")
		if member != "" && lesson != "" && exists(hc.Ctx, hc.Tx, `SELECT 1 FROM lms_course_progress WHERE member = $1 AND lesson = $2`, member, lesson) {
			return &compat.Error{ExcType: "UniqueValidationError", Status: 409, Messages: []string{"Progress is already recorded for this lesson."}}
		}
		return nil
	})
	p.Hooks.On("LMS Course Progress", hooks.Validate, func(hc *hooks.Ctx) error {
		// course fetches through chapter, which itself fetches through lesson; resolve
		// the chain here so the field order of the doctype does not matter.
		if l := hc.Doc.Str("lesson"); l != "" {
			if ch := scalar(hc.Ctx, hc.Tx, `SELECT chapter FROM course_lesson WHERE name = $1`, l); ch != "" {
				hc.Doc["chapter"] = ch
			}
		}
		return enforceMemberOwnership(hc)
	})
	p.Hooks.On("LMS Course Progress", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		return recalculateCourseProgress(hc.Ctx, p, hc.Doc.Str("course"), hc.Doc.Str("member"))
	})
	p.Hooks.On("LMS Course Progress", hooks.AfterDelete, func(hc *hooks.Ctx) error {
		return recalculateCourseProgress(hc.Ctx, p, hc.Doc.Str("course"), hc.Doc.Str("member"))
	})
}

// enforceMemberOwnership ports LMSCourseProgress.enforce_member_ownership.
func enforceMemberOwnership(hc *hooks.Ctx) error {
	if hc.Actor.IsAdmin() || hc.Actor.HasAnyRole(privilegedRoles...) {
		return nil
	}
	if m := hc.Doc.Str("member"); m != "" && m != hc.Actor.User {
		return compat.Permission("You can only record progress for your own account.")
	}
	hc.Doc["member"] = hc.Actor.User
	return nil
}

func validateQuizID(ctx context.Context, q store.DB, d document.Doc) error {
	if qid := d.Str("quiz_id"); qid != "" && !exists(ctx, q, `SELECT 1 FROM lms_quiz WHERE name = $1`, qid) {
		return compat.Validation("Invalid Quiz ID")
	}
	for _, field := range []string{"content", "instructor_content"} {
		for _, b := range editorjsBlocks(d.Str(field)) {
			if blockType(b) != "quiz" {
				continue
			}
			quiz := str(blockData(b)["quiz"])
			if !exists(ctx, q, `SELECT 1 FROM lms_quiz WHERE name = $1`, quiz) {
				return compat.Validation("Invalid Quiz ID in content")
			}
			if _, err := q.Exec(ctx, `UPDATE lms_quiz SET course = $2, lesson = $3 WHERE name = $1`, quiz, nilIfEmpty(d.Str("course")), d.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func enqueueProgressRecalculation(p *platform.Platform, ctx context.Context, q store.DB, d document.Doc) {
	course := d.Str("course")
	if course == "" || d.Str("chapter") == "" {
		return
	}
	members, _ := pluck(ctx, q, `SELECT member FROM lms_enrollment WHERE course = $1`, course)
	if len(members) == 0 {
		return
	}
	model.AfterCommit(ctx, func() {
		p.Jobs.Enqueue("recalculate_course_progress", func(jctx context.Context) error {
			jctx = model.Sudo(actor.With(jctx, actor.System))
			for _, m := range members {
				if err := recalculateCourseProgress(jctx, p, course, m); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// cleanupLessonBackreferences ports course_lesson.cleanup_lesson_backreferences.
func cleanupLessonBackreferences(ctx context.Context, p *platform.Platform, q store.DB, lesson string) error {
	notes, err := pluck(ctx, q, `SELECT name FROM lms_lesson_note WHERE lesson = $1`, lesson)
	if err != nil {
		return err
	}
	sctx := model.Sudo(ctx)
	for _, n := range notes {
		if err := p.Model.Delete(sctx, "LMS Lesson Note", n); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		`UPDATE lms_quiz SET lesson = NULL WHERE lesson = $1`,
		`UPDATE lms_enrollment SET current_lesson = NULL WHERE current_lesson = $1`,
		`UPDATE lms_assignment_submission SET lesson = NULL WHERE lesson = $1`,
	} {
		if _, err := q.Exec(ctx, stmt, lesson); err != nil {
			return err
		}
	}
	return nil
}

// lessonCount ports utils.get_lesson_count.
func lessonCount(ctx context.Context, q store.DB, course string) int64 {
	return count(ctx, q, `SELECT count(*) FROM lesson_reference WHERE parent IN (SELECT chapter FROM chapter_reference WHERE parent = $1)`, course)
}

// courseProgress ports utils.get_course_progress (flt(..., 3)).
func courseProgress(ctx context.Context, q store.DB, course, member string) float64 {
	n := lessonCount(ctx, q, course)
	if n == 0 {
		return 0
	}
	done := count(ctx, q, `SELECT count(*) FROM lms_course_progress WHERE course = $1 AND member = $2 AND status = 'Complete'`, course, member)
	return roundHalfEven(float64(done)/float64(n)*100, 3)
}

// roundHalfEven matches frappe.utils.flt rounding (banker's on the precision digit).
func roundHalfEven(v float64, prec int) float64 {
	s := strconv.FormatFloat(v, 'f', prec+6, 64)
	f, _ := strconv.ParseFloat(s, 64)
	pow := math.Pow(10, float64(prec))
	return math.RoundToEven(f*pow) / pow
}

// recalculateCourseProgress ports utils.recalculate_course_progress.
func recalculateCourseProgress(ctx context.Context, p *platform.Platform, course, member string) error {
	q := p.Model.DB(ctx)
	progress := courseProgress(ctx, q, course, member)
	name := scalar(ctx, q, `SELECT name FROM lms_enrollment WHERE member = $1 AND course = $2 ORDER BY creation LIMIT 1`, member, course)
	if name == "" {
		return updateProgramProgress(ctx, q, member)
	}
	return updateEnrollment(ctx, p, name, document.Doc{"progress": progress})
}

// updateEnrollment ports lms_enrollment.update_enrollment/_write_enrollment: a raw
// write of the changed fields followed by a manual on_update dispatch.
func updateEnrollment(ctx context.Context, p *platform.Platform, name string, values document.Doc) error {
	q := p.Model.DB(ctx)
	old, err := p.Store.Get(ctx, q, "LMS Enrollment", name)
	if err != nil {
		return err
	}
	changed := document.Doc{}
	for k, v := range values {
		if document.ToString(old[k]) != document.ToString(v) {
			changed[k] = v
		}
	}
	if len(changed) == 0 {
		return nil
	}
	if _, err := q.Exec(ctx, `UPDATE lms_enrollment SET `+setClause(changed)+` WHERE name = $1`, append([]any{name}, setArgs(changed)...)...); err != nil {
		return err
	}
	doc := old.Clone()
	for k, v := range changed {
		doc[k] = v
	}
	// LMS Enrollment.on_update is update_program_progress.
	return updateProgramProgress(ctx, q, doc.Str("member"))
}

func setClause(d document.Doc) string {
	s := ""
	i := 2
	for _, k := range sortedKeys(d) {
		if s != "" {
			s += ", "
		}
		s += store.QI(k) + " = $" + strconv.Itoa(i)
		i++
	}
	return s
}

func setArgs(d document.Doc) []any {
	var out []any
	for _, k := range sortedKeys(d) {
		out = append(out, nilIfEmptyAny(d[k]))
	}
	return out
}

func nilIfEmptyAny(v any) any {
	if s, ok := v.(string); ok && s == "" {
		return nil
	}
	return v
}

// updateProgramProgress ports lms_enrollment.update_program_progress.
func updateProgramProgress(ctx context.Context, q store.DB, member string) error {
	if !tableExists(ctx, q, "lms_program_member") {
		return nil
	}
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
		avg := math.Ceil(total / float64(len(courses)))
		if _, err := q.Exec(ctx, `UPDATE lms_program_member SET progress = $2 WHERE name = $1`, r.Str("name"), avg); err != nil {
			slog.Warn("program progress update failed", "err", err)
			return err
		}
	}
	return nil
}

func sortedKeys(d document.Doc) []string {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// assessmentBlockKeys / legacyMacroDoctypes / assessmentMap port lesson_assessments.py.
var (
	assessmentMap       = map[string]string{"quiz": "LMS Quiz", "assignment": "LMS Assignment", "program": "LMS Programming Exercise"}
	assessmentBlockKeys = map[string]string{"quiz": "quiz", "assignment": "assignment", "program": "exercise"}
	legacyMacroDoctypes = map[string]string{"Quiz": "LMS Quiz", "Assignment": "LMS Assignment"}
)

type placement struct{ doctype, name string }

func extractLessonAssessments(body, content string) []placement {
	var out []placement
	if content != "" {
		for _, b := range editorjsBlocks(content) {
			bt, d := blockType(b), blockData(b)
			if dt, key := assessmentMap[bt], assessmentBlockKeys[bt]; dt != "" && key != "" && str(d[key]) != "" {
				out = append(out, placement{dt, str(d[key])})
			}
			if bt == "upload" {
				rows, _ := d["quizzes"].([]any)
				for _, r := range rows {
					if rm, ok := r.(map[string]any); ok && str(rm["quiz"]) != "" {
						out = append(out, placement{"LMS Quiz", str(rm["quiz"])})
					}
				}
			}
		}
		return out
	}
	for _, m := range findMacros(body) {
		if dt := legacyMacroDoctypes[m.Name]; dt != "" && m.Arg != "" {
			out = append(out, placement{dt, m.Arg})
		}
	}
	return out
}

// lessonAssessmentRows ports lesson_assessments.lesson_assessment_rows.
func lessonAssessmentRows(ctx context.Context, q store.DB, body, content, instructorContent string) []document.Doc {
	order := []placement{}
	instructorOnly := map[placement]int{}
	for _, p := range extractLessonAssessments(body, content) {
		if _, seen := instructorOnly[p]; !seen {
			order = append(order, p)
		}
		instructorOnly[p] = 0
	}
	for _, p := range extractLessonAssessments("", instructorContent) {
		if _, seen := instructorOnly[p]; !seen {
			order = append(order, p)
			instructorOnly[p] = 1
		}
	}
	rows := []document.Doc{}
	for _, p := range order {
		if !exists(ctx, q, `SELECT 1 FROM `+store.QI(schema.TableName(p.doctype))+` WHERE name = $1`, p.name) {
			continue
		}
		rows = append(rows, document.Doc{"assessment_type": p.doctype, "assessment_name": p.name, "instructor_only": instructorOnly[p]})
	}
	return rows
}
