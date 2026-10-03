package lesson

import (
	"context"
	"log/slog"
	"mime"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/domain/access"
	"lms/internal/files"
	"lms/internal/platform"
	"lms/internal/store"
)

// studentContentFields are lesson fields a student may reach (course_lesson.STUDENT_CONTENT_FIELDS).
var studentContentFields = []string{"content", "body"}

// lessonReference is course_lesson._LessonReference.
type lessonReference struct {
	lesson         string
	instructorOnly bool
	attached       bool
	owner          string
	canonical      bool
	untouched      bool
}

// resolveLessonReferences ports course_lesson._resolve_lesson_references.
func resolveLessonReferences(ctx context.Context, q store.DB, fileURL string) ([]lessonReference, error) {
	rows, err := queryMaps(ctx, q, `SELECT owner, creation = modified AS untouched, attached_to_doctype, attached_to_name, attached_to_field
		FROM file WHERE file_url = $1 AND is_private = 1 ORDER BY creation ASC, name ASC`, fileURL)
	if err != nil {
		return nil, err
	}
	canonicalOwner := ""
	if len(rows) > 0 {
		canonicalOwner = rows[0].Str("owner")
	}
	var refs []lessonReference
	for _, r := range rows {
		if r.Str("attached_to_doctype") != "Course Lesson" || r.Str("attached_to_name") == "" {
			continue
		}
		field := r.Str("attached_to_field")
		refs = append(refs, lessonReference{
			lesson: r.Str("attached_to_name"), instructorOnly: field == "" || instructorFields[field], attached: true,
			owner: r.Str("owner"), canonical: r.Str("owner") == canonicalOwner, untouched: r["untouched"] == true,
		})
	}
	search := func(field string, instructorOnly bool) error {
		names, err := pluck(ctx, q, `SELECT name FROM course_lesson WHERE strpos(`+store.QI(field)+`, $1) > 0`, fileURL)
		for _, n := range names {
			refs = append(refs, lessonReference{n, instructorOnly, false, canonicalOwner, true, true})
		}
		return err
	}
	for _, f := range studentContentFields {
		if err := search(f, false); err != nil {
			return nil, err
		}
	}
	for _, f := range []string{"instructor_content", "instructor_notes"} {
		if err := search(f, true); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

type vouched struct {
	lesson         string
	instructorOnly bool
}

// referencesVouchedByOwner ports course_lesson._references_vouched_by_owner.
func referencesVouchedByOwner(ctx context.Context, q store.DB, refs []lessonReference) ([]vouched, error) {
	var lessons []string
	for _, r := range refs {
		lessons = append(lessons, r.lesson)
	}
	rows, err := queryMaps(ctx, q, `SELECT name, course, owner FROM course_lesson WHERE name = ANY($1)`, lessons)
	if err != nil {
		return nil, err
	}
	lessonCourse, lessonOwner := map[string]string{}, map[string]string{}
	var courses []string
	for _, r := range rows {
		lessonCourse[r.Name()] = r.Str("course")
		lessonOwner[r.Name()] = r.Str("owner")
		courses = append(courses, r.Str("course"))
	}
	trusted := refs
	borrowed := map[string]bool{}
	for _, r := range refs {
		if r.attached && !r.canonical {
			borrowed[r.owner] = true
		}
	}
	if len(borrowed) > 0 {
		var users []string
		for u := range borrowed {
			users = append(users, u)
		}
		mods := access.ModeratorsAmong(ctx, q, users)
		trusted = nil
		for _, r := range refs {
			if r.canonical || mods[r.owner] {
				trusted = append(trusted, r)
			}
		}
	}
	authored := map[string]map[string]bool{}
	for _, r := range trusted {
		if _, done := authored[r.owner]; !done && r.owner != "" {
			authored[r.owner] = access.CoursesAuthoredBy(ctx, q, r.owner, courses)
		}
	}
	var out []vouched
	for _, r := range trusted {
		owner, hasLesson := lessonOwner[r.lesson]
		placedByUploader := r.attached && r.canonical && hasLesson
		if c, ok := lessonCourse[r.lesson]; ok && authored[r.owner][c] {
			out = append(out, vouched{r.lesson, r.instructorOnly})
		} else if placedByUploader && (owner == r.owner || r.untouched) {
			out = append(out, vouched{r.lesson, r.instructorOnly})
		}
	}
	return out, nil
}

func denyResource(user, fileURL, reason string) error {
	slog.Warn("Lesson resource access denied", "user", user, "file_url", fileURL, "reason", reason)
	return compat.Permission("Not permitted")
}

// resourcePath gates file_url for user and returns the disk path to stream.
func resourcePath(ctx context.Context, p *platform.Platform, f *files.Files, user, fileURL string) (string, string, error) {
	if decoded, err := url.PathUnescape(fileURL); err == nil {
		fileURL = decoded
	}
	if strings.Contains(fileURL, "..") {
		return "", "", compat.Validation("Invalid file path")
	}
	q := p.Model.DB(ctx)
	fileName := scalar(ctx, q, `SELECT coalesce(file_name, '') FROM file WHERE file_url = $1 AND is_private = 1 ORDER BY creation LIMIT 1`, fileURL)
	if !exists(ctx, q, `SELECT 1 FROM file WHERE file_url = $1 AND is_private = 1`, fileURL) {
		return "", "", denyResource(user, fileURL, "no matching private file")
	}
	refs, err := resolveLessonReferences(ctx, q, fileURL)
	if err != nil {
		return "", "", err
	}
	if len(refs) == 0 {
		return "", "", denyResource(user, fileURL, "file not referenced by any lesson")
	}
	vs, err := referencesVouchedByOwner(ctx, q, refs)
	if err != nil {
		return "", "", err
	}
	if len(vs) == 0 {
		return "", "", denyResource(user, fileURL, "no referencing lesson belongs to a course the file owner authors")
	}
	for _, v := range vs {
		if access.CanAccessLesson(ctx, p.Store, q, v.lesson, user, v.instructorOnly) {
			path := f.PathFor(fileURL)
			if path == "" {
				return "", "", compat.NotFound("File not found")
			}
			return path, fileName, nil
		}
	}
	return "", "", denyResource(user, fileURL, "can_access_lesson denied for all references")
}

// serveResource ports course_lesson.serve_resource (raw byte response).
func serveResource(p *platform.Platform, f *files.Files) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		raw, ok := a["file_url"].(string)
		if !ok {
			return nil, compat.Validation("file_url must be a string")
		}
		path, name, err := resourcePath(c.Request().Context(), p, f, userOf(c), raw)
		if err != nil {
			return nil, err
		}
		h := c.Response().Header()
		h.Set("Cache-Control", "private, no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		disposition := "inline"
		if ct := mime.TypeByExtension(filepath.Ext(path)); ct == "" || strings.Contains(ct, "html") || strings.Contains(ct, "svg") || strings.Contains(ct, "javascript") {
			disposition = "attachment" // never render uploaded markup same-origin
		}
		h.Set("Content-Disposition", disposition+`; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
		return nil, serveScormFile(c, path)
	}
}
