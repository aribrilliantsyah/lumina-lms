// Package lesson — Chapters and lessons: outline, lesson body, ordering, progress, SCORM, serve_resource, video watch (P2).
package lesson

import (
	"context"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerPerms(p, f)
	registerControllers(p)
	scorm := &scormStore{site: f.Dir, files: f}

	m := p.Methods
	m.AddGuest("lms.lms.utils.get_course_outline", getCourseOutline(p))
	m.AddGuest("lms.lms.utils.get_lesson", getLesson(p))
	m.Add("lms.lms.utils.get_lesson_creation_details", getLessonCreationDetails(p))
	m.Add("lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", getScormPlayback(p))

	m.Add("lms.lms.api.create_lesson", createLesson(p))
	m.Add("lms.lms.api.delete_lesson", deleteLesson(p))
	m.Add("lms.lms.api.delete_chapter", deleteChapter(p, scorm))
	m.Add("lms.lms.api.update_lesson_index", updateLessonIndex(p))
	m.Add("lms.lms.api.update_chapter_index", updateChapterIndex(p))
	m.Add("lms.lms.doctype.course_lesson.course_lesson.save_progress", saveProgress(p))
	m.Add("lms.lms.api.mark_lesson_progress", markLessonProgress(p))
	m.Add("lms.lms.api.track_video_watch_duration", trackVideoWatchDuration(p))
	m.Add("lms.lms.api.get_lesson_completion_stats", getLessonCompletionStats(p))
	p.Methods.Register(compat.Method{Name: "lms.lms.doctype.course_lesson.course_lesson.serve_resource",
		Handler: serveResource(p, f), AllowGuest: true, Raw: true})
	p.Methods.Register(compat.Method{Name: "lms.lms.api.upsert_chapter", Handler: upsertChapter(p, scorm), Methods: []string{"POST"}})
	p.Periodic("rename_settled_untitled_lessons", "@daily", func(ctx context.Context) error {
		return renameSettledUntitledLessons(ctx, p)
	})
	return nil
}

// Mount serves extracted SCORM packages (lms/page_renderers.py SCORMRenderer).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {
	scorm := &scormStore{site: f.Dir, files: f}
	e.GET("/scorm/*", scorm.serve(p))
}
