package lesson

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// lessonCourse ports course_lesson.get_lesson_course (lesson.chapter.course).
func lessonCourse(ctx context.Context, q store.DB, lesson string) string {
	return access.ResolveLessonCourse(ctx, q, lesson)
}

// saveProgress ports course_lesson.save_progress.
func saveProgress(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		lesson, ok := a["lesson"].(string)
		course, cerr := strArg(a, "course", "")
		if !ok || cerr != nil {
			return nil, compat.Validation("Lesson and course must be strings.")
		}
		var scorm map[string]any
		if a.Has("scorm_details") {
			if err := a.JSON("scorm_details", &scorm); err != nil {
				return nil, compat.Validation("scorm_details must be an object")
			}
		}
		return doSaveProgress(ctx, p, q, user, lesson, course, scorm)
	})
}

func doSaveProgress(ctx context.Context, p *platform.Platform, q store.DB, user, lesson, course string, scorm map[string]any) (any, error) {
	lc := lessonCourse(ctx, q, lesson)
	if lc == "" {
		return nil, compat.Validation("Invalid lesson.")
	}
	if course != "" && course != lc {
		return nil, compat.Validation("This lesson does not belong to the course.")
	}
	course = lc
	membership := scalar(ctx, q, `SELECT name FROM lms_enrollment WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, course, user)
	if membership == "" {
		return 0, nil
	}
	if access.LockedLessons(ctx, q, course, user)[lesson] {
		return nil, compat.Permission("Complete the previous lesson before marking this one as done.")
	}
	existing := scalar(ctx, q, `SELECT name FROM lms_course_progress WHERE lesson = $1 AND member = $2 ORDER BY creation LIMIT 1`, lesson, user)
	completed := exists(ctx, q, `SELECT 1 FROM lms_course_progress WHERE lesson = $1 AND member = $2 AND status = 'Complete'`, lesson, user)

	quizDone, assignmentDone := quizProgress(ctx, q, lesson, user), assignmentProgress(ctx, q, lesson, user)
	if !settingEnforced(ctx, p, "enforce_quiz_completion") {
		quizDone = true
	}
	if !settingEnforced(ctx, p, "enforce_assignment_completion") {
		assignmentDone = true
	}
	hasScorm := len(scorm) > 0
	isComplete := hasScorm && compat.Truthy(scorm["is_complete"])
	status, content := "Partially Complete", scorm["scorm_content"]
	if isComplete {
		status, content = "Complete", ""
	}
	// The progress row is the system's write (ignore_permissions) on the member's behalf.
	sctx := model.Sudo(ctx)
	switch {
	case existing == "" && quizDone && assignmentDone && !hasScorm:
		if err := insertProgress(sctx, p, document.Doc{"lesson": lesson, "status": "Complete", "member": user}); err != nil {
			return nil, err
		}
	case hasScorm && !completed && existing == "":
		if err := insertProgress(sctx, p, document.Doc{"lesson": lesson, "status": status, "member": user, "scorm_content": content}); err != nil {
			return nil, err
		}
	case hasScorm && !completed && existing != "":
		if _, err := q.Exec(ctx, `UPDATE lms_course_progress SET lesson = $2, status = $3, member = $4, scorm_content = $5, modified = now() WHERE name = $1`,
			existing, lesson, status, user, nilIfEmptyAny(content)); err != nil {
			return nil, err
		}
	}
	next := ""
	if (existing == "" && quizDone && assignmentDone && !hasScorm) || (isComplete && !completed) {
		next = nextLesson(ctx, q, course, lesson)
	}
	progress := courseProgress(ctx, q, course, user)
	current := lesson
	if next != "" {
		current = next
	}
	if err := updateEnrollment(ctx, p, membership, document.Doc{"current_lesson": current, "progress": progress}); err != nil {
		return nil, err
	}
	model.AfterCommit(ctx, func() {
		p.RT.PublishUser(user, "update_lesson_progress", map[string]any{"course": course, "lesson": lesson, "progress": progress})
	})
	return progress, nil
}

func insertProgress(ctx context.Context, p *platform.Platform, d document.Doc) error {
	d["doctype"] = "LMS Course Progress"
	_, err := p.Model.Insert(ctx, d)
	var ce *compat.Error
	if errors.As(err, &ce) && ce.ExcType == "UniqueValidationError" {
		return nil // a concurrent request created the progress doc
	}
	return err
}

// settingEnforced reads an enforcement toggle; missing means enforced.
func settingEnforced(ctx context.Context, p *platform.Platform, field string) bool {
	v := common.Setting(ctx, p, field)
	if v == nil {
		return true
	}
	return compat.Truthy(v)
}

// nextLesson ports course_lesson.get_next_lesson.
func nextLesson(ctx context.Context, q store.DB, course, lesson string) string {
	ref, _ := queryMap(ctx, q, `SELECT idx, parent FROM lesson_reference WHERE lesson = $1 ORDER BY creation LIMIT 1`, lesson)
	if ref == nil {
		return ""
	}
	parent := ref.Str("parent")
	idx := ref.Int("idx")
	if idx < count(ctx, q, `SELECT count(*) FROM lesson_reference WHERE parent = $1`, parent) {
		return scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, parent, idx+1)
	}
	chRef, _ := queryMap(ctx, q, `SELECT idx FROM chapter_reference WHERE parent = $1 AND chapter = $2 LIMIT 1`, course, parent)
	if chRef == nil || chRef.Int("idx") >= count(ctx, q, `SELECT count(*) FROM chapter_reference WHERE parent = $1`, course) {
		return ""
	}
	nextCh := scalar(ctx, q, `SELECT chapter FROM chapter_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, course, chRef.Int("idx")+1)
	return scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 AND idx = 1 LIMIT 1`, nextCh)
}

func lessonBodies(ctx context.Context, q store.DB, lesson string) (string, string) {
	d, _ := queryMap(ctx, q, `SELECT body, content FROM course_lesson WHERE name = $1`, lesson)
	if d == nil {
		return "", ""
	}
	return d.Str("body"), d.Str("content")
}

// quizProgress ports course_lesson.get_quiz_progress.
func quizProgress(ctx context.Context, q store.DB, lesson, user string) bool {
	body, content := lessonBodies(ctx, q, lesson)
	var quizzes []any
	if content != "" {
		for _, b := range editorjsBlocks(content) {
			d := blockData(b)
			switch blockType(b) {
			case "quiz":
				quizzes = append(quizzes, d["quiz"])
			case "upload":
				rows, _ := d["quizzes"].([]any)
				for _, r := range rows {
					if rm, ok := r.(map[string]any); ok {
						quizzes = append(quizzes, rm["quiz"])
					}
				}
			}
		}
	} else if body != "" {
		for _, m := range findMacros(body) {
			if m.Name == "Quiz" {
				quizzes = append(quizzes, m.Arg)
			}
		}
	}
	for _, quiz := range quizzes {
		qs := document.ToString(quiz)
		var pass *float64
		_ = q.QueryRow(ctx, `SELECT passing_percentage FROM lms_quiz WHERE name = $1`, qs).Scan(&pass)
		threshold := 0.0
		if pass != nil {
			threshold = *pass
		}
		if !exists(ctx, q, `SELECT 1 FROM lms_quiz_submission WHERE quiz = $1 AND member = $2 AND percentage >= $3`, qs, user, threshold) {
			return false
		}
	}
	return true
}

// assignmentProgress ports course_lesson.get_assignment_progress.
func assignmentProgress(ctx context.Context, q store.DB, lesson, user string) bool {
	body, content := lessonBodies(ctx, q, lesson)
	var assignments []string
	if content != "" {
		for _, b := range editorjsBlocks(content) {
			if blockType(b) == "assignment" {
				assignments = append(assignments, document.ToString(blockData(b)["assignment"]))
			}
		}
	} else if body != "" {
		for _, m := range findMacros(body) {
			if m.Name == "Assignment" {
				assignments = append(assignments, m.Arg)
			}
		}
	}
	for _, as := range assignments {
		if !exists(ctx, q, `SELECT 1 FROM lms_assignment_submission WHERE assignment = $1 AND member = $2`, as, user) {
			return false
		}
	}
	return true
}

// markLessonProgress ports api.mark_lesson_progress.
func markLessonProgress(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		course := a.String("course")
		chapter := scalar(ctx, q, `SELECT chapter FROM chapter_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, course, a.Int("chapter_number", 0))
		lesson := scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, chapter, a.Int("lesson_number", 0))
		if lesson == "" {
			return nil, compat.Validation("Lesson and course must be strings.")
		}
		_, err := doSaveProgress(ctx, p, q, user, lesson, course, nil)
		return nil, err
	})
}

// trackVideoWatchDuration ports api.track_video_watch_duration.
func trackVideoWatchDuration(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		lesson, ok := a["lesson"].(string)
		if !ok {
			return nil, compat.Validation("Lesson must be a string.")
		}
		if !access.CanAccessLesson(ctx, p.Store, q, lesson, user, false) {
			return nil, compat.Permission("You do not have access to this lesson.")
		}
		var videos []map[string]any
		if err := a.JSON("videos", &videos); err != nil {
			return nil, compat.Validation("videos must be a list")
		}
		for _, v := range videos {
			source := v["source"]
			row, err := queryMap(ctx, q, `SELECT name, watch_time FROM lms_video_watch_duration WHERE lesson = $1 AND source IS NOT DISTINCT FROM $2 AND member = $3 LIMIT 1`,
				lesson, nilIfEmptyAny(source), user)
			if err != nil {
				return nil, err
			}
			wt := watchTimeString(v["watch_time"])
			if row != nil {
				if document.ToFloat(row["watch_time"]) < document.ToFloat(v["watch_time"]) {
					if _, err := q.Exec(ctx, `UPDATE lms_video_watch_duration SET watch_time = $4, modified = now() WHERE lesson = $1 AND source IS NOT DISTINCT FROM $2 AND member = $3`,
						lesson, nilIfEmptyAny(source), user, wt); err != nil {
						return nil, err
					}
				}
				continue
			}
			if _, err := p.Model.Insert(ctx, document.Doc{"doctype": "LMS Video Watch Duration", "lesson": lesson,
				"source": source, "watch_time": wt, "member": user}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
}

// watchTimeString stores watch_time (a Data field) the way str() would.
func watchTimeString(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return document.ToString(v)
}

// getLessonCompletionStats ports api.get_lesson_completion_stats.
func getLessonCompletionStats(p *platform.Platform) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		act := actor.From(ctx)
		if !act.IsAdmin() && !act.HasAnyRole("Course Creator", "Moderator") {
			return nil, compat.Validation("You do not have permission to access lesson completion stats.")
		}
		course := a.String("course")
		return queryMaps(ctx, p.Model.DB(ctx), `SELECT min(lr.idx) AS idx, min(cr.idx) AS chapter_idx,
			min(cp.lesson) AS lesson, min(l.title) AS title, l.name AS lesson_name, count(cp.name) AS completion_count
			FROM lesson_reference lr
			JOIN chapter_reference cr ON lr.parent = cr.chapter
			JOIN course_lesson l ON lr.lesson = l.name
			LEFT JOIN lms_course_progress cp ON cp.lesson = lr.lesson AND cp.course = $1 AND cp.status = 'Complete'
			WHERE cr.parent = $1
			GROUP BY lr.lesson, l.name
			ORDER BY min(cr.idx), min(lr.idx)`, course)
	}
}
