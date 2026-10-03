// Package lesson — Chapters and lessons: outline, lesson body, ordering, progress, SCORM, serve_resource, video watch (P2).
package lesson

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerPerms(p, f)
	registerControllers(p)

	m := p.Methods
	m.AddGuest("lms.lms.utils.get_course_outline", getCourseOutline(p))
	m.AddGuest("lms.lms.utils.get_lesson", getLesson(p))
	m.Add("lms.lms.utils.get_lesson_creation_details", getLessonCreationDetails(p))
	m.Add("lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", getScormPlayback(p))
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
