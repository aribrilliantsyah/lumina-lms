package lesson

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// inTx runs a write method atomically, like a Frappe request.
func inTx(p *platform.Platform, fn func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error)) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		var out any
		user := userOf(c)
		err := p.Model.Tx(c.Request().Context(), func(ctx context.Context, tx pgx.Tx) error {
			var err error
			out, err = fn(ctx, tx, user, a)
			return err
		})
		return out, err
	}
}

// strArg is a whitelisted `str` argument: absent/null → "", non-string → error.
func strArg(a compat.Args, key, msg string) (string, error) {
	v, ok := a[key]
	if !ok || v == nil {
		return "", nil
	}
	s, isStr := v.(string)
	if !isStr {
		return "", compat.Validation("%s", msg)
	}
	return s, nil
}

func chapterCourse(ctx context.Context, q store.DB, chapter string) string {
	return scalar(ctx, q, `SELECT course FROM course_chapter WHERE name = $1`, chapter)
}

// createLesson ports api.create_lesson.
func createLesson(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		chapter := a.String("chapter")
		course := chapterCourse(ctx, q, chapter)
		if course == "" {
			return nil, compat.Validation("Invalid chapter.")
		}
		if !access.CanModifyCourse(ctx, q, course, user) {
			return nil, compat.Permission("You do not have permission to add a lesson.")
		}
		idx := count(ctx, q, `SELECT count(*) FROM lesson_reference WHERE parent = $1`, chapter) + 1
		return addLesson(ctx, p, q, user, "Untitled lesson", chapter, course, int(idx))
	})
}

// addLesson ports api.add_lesson: insert the lesson (permission-checked) and its reference.
func addLesson(ctx context.Context, p *platform.Platform, q store.DB, user, title, chapter, course string, idx int) (string, error) {
	l, err := p.Model.Insert(ctx, document.Doc{"doctype": "Course Lesson", "title": title, "chapter": chapter, "course": course})
	if err != nil {
		return "", err
	}
	if err := insertChildRow(ctx, q, "lesson_reference", chapter, "Course Chapter", "lessons", idx, "lesson", l.Name(), user); err != nil {
		return "", err
	}
	return l.Name(), nil
}

// deleteLesson ports api.delete_lesson.
func deleteLesson(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		lesson, chapter := a.String("lesson"), a.String("chapter")
		if !access.CanModifyCourse(ctx, q, chapterCourse(ctx, q, chapter), user) {
			return nil, compat.Permission("You do not have permission to delete this lesson.")
		}
		lessons, err := pluck(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 ORDER BY idx`, chapter)
		if err != nil {
			return nil, err
		}
		lessons, ok := pyRemove(lessons, lesson)
		if !ok {
			return nil, compat.Validation("list.remove(x): x not in list")
		}
		if _, err := q.Exec(ctx, `DELETE FROM lesson_reference WHERE parent = $1 AND lesson = $2`, chapter, lesson); err != nil {
			return nil, err
		}
		if err := updateLessonRefIndex(ctx, q, lessons, chapter); err != nil {
			return nil, err
		}
		if err := deleteLessonDependants(ctx, q, lesson); err != nil {
			return nil, err
		}
		return nil, p.Model.Delete(ctx, "Course Lesson", lesson)
	})
}

// deleteLessonDependants removes progress, watch time and discussions of a lesson.
func deleteLessonDependants(ctx context.Context, q store.DB, lesson string) error {
	for _, stmt := range []string{
		`DELETE FROM lms_course_progress WHERE lesson = $1`,
		`DELETE FROM lms_video_watch_duration WHERE lesson = $1`,
	} {
		if _, err := q.Exec(ctx, stmt, lesson); err != nil {
			return err
		}
	}
	if !tableExists(ctx, q, "discussion_topic") {
		return nil
	}
	topics, err := pluck(ctx, q, `SELECT name FROM discussion_topic WHERE reference_doctype = 'Course Lesson' AND reference_docname = $1`, lesson)
	if err != nil {
		return err
	}
	for _, t := range topics {
		if tableExists(ctx, q, "discussion_reply") {
			if _, err := q.Exec(ctx, `DELETE FROM discussion_reply WHERE topic = $1`, t); err != nil {
				return err
			}
		}
		if _, err := q.Exec(ctx, `DELETE FROM discussion_topic WHERE name = $1`, t); err != nil {
			return err
		}
	}
	return nil
}

func updateLessonRefIndex(ctx context.Context, q store.DB, lessons []string, chapter string) error {
	for _, l := range lessons {
		if _, err := q.Exec(ctx, `UPDATE lesson_reference SET idx = $3 WHERE lesson = $1 AND parent = $2`, l, chapter, pyIndex(lessons, l)+1); err != nil {
			return err
		}
	}
	return nil
}

// updateLessonIndex ports api.update_lesson_index.
func updateLessonIndex(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		lesson, source, target := a.String("lesson"), a.String("sourceChapter"), a.String("targetChapter")
		idx := a.Int("idx", 0)
		sourceCourse := chapterCourse(ctx, q, source)
		if !access.CanModifyCourse(ctx, q, sourceCourse, user) {
			return nil, compat.Permission("You do not have permission to modify this lesson.")
		}
		targetCourse := sourceCourse
		sameChapter := source == target
		if !sameChapter {
			targetCourse = chapterCourse(ctx, q, target)
			if targetCourse == "" {
				return nil, compat.NotFound("Chapter %s does not exist.", target)
			}
			if !access.CanModifyCourse(ctx, q, targetCourse, user) {
				return nil, compat.Permission("You do not have permission to modify this lesson.")
			}
		}
		lessons, err := pluck(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 ORDER BY idx`, source)
		if err != nil {
			return nil, err
		}
		lessons, ok := pyRemove(lessons, lesson)
		if !ok {
			return nil, compat.Validation("list.remove(x): x not in list")
		}
		if sameChapter {
			lessons = pyInsert(lessons, idx, lesson)
		} else if _, err := q.Exec(ctx, `DELETE FROM lesson_reference WHERE parent = $1 AND lesson = $2`, source, lesson); err != nil {
			return nil, err
		}
		if err := updateLessonRefIndex(ctx, q, lessons, source); err != nil {
			return nil, err
		}
		if sameChapter {
			return nil, nil
		}
		targets, err := pluck(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 ORDER BY idx`, target)
		if err != nil {
			return nil, err
		}
		targets = pyInsert(targets, idx, lesson)
		if err := insertChildRow(ctx, q, "lesson_reference", target, "Course Chapter", "lessons", 0, "lesson", lesson, user); err != nil {
			return nil, err
		}
		if err := updateLessonRefIndex(ctx, q, targets, target); err != nil {
			return nil, err
		}
		_, err = q.Exec(ctx, `UPDATE course_lesson SET chapter = $2, course = $3, modified = now() WHERE name = $1`, lesson, target, targetCourse)
		return nil, err
	})
}

// updateChapterIndex ports api.update_chapter_index.
func updateChapterIndex(p *platform.Platform) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		chapter, course := a.String("chapter"), a.String("course")
		if !access.CanModifyCourse(ctx, q, course, user) {
			return nil, compat.Permission("You do not have permission to modify this chapter.")
		}
		chapters, err := pluck(ctx, q, `SELECT chapter FROM chapter_reference WHERE parent = $1 ORDER BY idx`, course)
		if err != nil {
			return nil, err
		}
		chapters, _ = pyRemove(chapters, chapter)
		chapters = pyInsert(chapters, a.Int("idx", 0), chapter)
		for i, ch := range chapters {
			if _, err := q.Exec(ctx, `UPDATE chapter_reference SET idx = $3 WHERE chapter = $1 AND parent = $2`, ch, course, i+1); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
}

// deleteChapter ports api.delete_chapter.
func deleteChapter(p *platform.Platform, scorm *scormStore) compat.Handler {
	return inTx(p, func(ctx context.Context, q store.DB, user string, a compat.Args) (any, error) {
		chapter, err := strArg(a, "chapter", "chapter must be a string")
		if err != nil {
			return nil, err
		}
		if !access.CanModifyCourse(ctx, q, chapterCourse(ctx, q, chapter), user) {
			return nil, compat.Permission("You do not have permission to delete this chapter.")
		}
		if exists(ctx, q, `SELECT 1 FROM course_chapter WHERE name = $1 AND is_scorm_package = 1`, chapter) {
			if err := scorm.deletePackage(ctx, q, chapter); err != nil {
				return nil, err
			}
		}
		course := scalar(ctx, q, `SELECT parent FROM chapter_reference WHERE chapter = $1 ORDER BY creation LIMIT 1`, chapter)
		lessons, err := pluck(ctx, q, `SELECT name FROM course_lesson WHERE chapter = $1`, chapter)
		if err != nil {
			return nil, err
		}
		for _, l := range lessons {
			if err := deleteLessonDependants(ctx, q, l); err != nil {
				return nil, err
			}
			if err := cleanupLessonBackreferences(model.Sudo(ctx), p, q, l); err != nil {
				return nil, err
			}
		}
		for _, stmt := range []string{
			`DELETE FROM chapter_reference WHERE chapter = $1`,
			`DELETE FROM lesson_reference WHERE parent = $1`,
			`DELETE FROM lms_lesson_assessment WHERE parenttype = 'Course Lesson' AND parent IN (SELECT name FROM course_lesson WHERE chapter = $1)`,
			`DELETE FROM course_lesson WHERE chapter = $1`,
			`DELETE FROM course_chapter WHERE name = $1`,
		} {
			if _, err := q.Exec(ctx, stmt, chapter); err != nil {
				return nil, err
			}
		}
		if course != "" {
			refs, err := pluck(ctx, q, `SELECT name FROM chapter_reference WHERE parent = $1 ORDER BY idx ASC`, course)
			if err != nil {
				return nil, err
			}
			for i, r := range refs {
				if _, err := q.Exec(ctx, `UPDATE chapter_reference SET idx = $2 WHERE name = $1`, r, i+1); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	})
}
