package lesson

import (
	"context"
	"log/slog"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// instructorFields hold instructor-only lesson media (permissions.INSTRUCTOR_FIELDS).
var instructorFields = map[string]bool{"instructor_content": true, "instructor_notes": true}

func isReadPType(pt perm.PType) bool {
	return pt == perm.Read || pt == perm.Select || pt == perm.Print
}

// isNewDoc mirrors doc.is_new(): the model passes unsaved docs without a creation stamp.
func isNewDoc(d document.Doc) bool { return d.Str("creation") == "" }

func registerPerms(p *platform.Platform, f *files.Files) {
	p.Perm.RegisterHasPermission("Course Chapter", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return chapterHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("Course Chapter", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return chapterQueryConditions(ctx, p, a), nil
	})
	p.Perm.RegisterHasPermission("Course Lesson", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return lessonHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("Course Lesson", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return lessonQueryConditions(ctx, p, a), nil
	})
	for dt, memberField := range courseRecordMemberFields {
		dt, memberField := dt, memberField
		p.Perm.RegisterHasPermission(dt, func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
			return courseRecordHasPermission(ctx, p, a, dt, memberField, doc, pt)
		})
		p.Perm.RegisterQueryCondition(dt, func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
			return courseRecordQueryConditions(ctx, p, a, dt, memberField), nil
		})
	}

	// The model checks "create" against an empty placeholder, so the incoming doc is
	// re-checked here the way Frappe runs has_permission on the full new document.
	// Actors without a create grant only get here via a sudo insert (ignore_permissions).
	for _, dt := range []string{"Course Chapter", "Course Lesson", "LMS Course Progress", "LMS Video Watch Duration"} {
		dt := dt
		p.Hooks.On(dt, hooks.BeforeInsert, func(hc *hooks.Ctx) error {
			if hc.Actor.IsAdmin() || !p.Perm.CanDoctype(hc.Actor, dt, perm.Create) {
				return nil
			}
			d := hc.Doc.Clone()
			d["doctype"] = dt
			if !p.Perm.Can(hc.Ctx, hc.Actor, dt, perm.Create, d) {
				return compat.Permission("No permission for %s", dt)
			}
			return nil
		})
	}

	f.RegisterAccess(func(ctx context.Context, a actor.Actor, file document.Doc) bool {
		return lessonFileAccess(ctx, p, a, file)
	})
}

// courseReadUnrestricted is `_course_read_condition(user) is None`.
func courseReadUnrestricted(ctx context.Context, p *platform.Platform, user string) bool {
	q := p.Model.DB(ctx)
	return access.IsSiteAdmin(ctx, q, user) || access.HasModeratorRole(ctx, q, user)
}

// courseReadSQL is `_course_read_condition` on the "lms_course" table.
func courseReadSQL(user string) sq.Sqlizer {
	return sq.Expr(`("lms_course"."published" = 1
		OR "lms_course"."name" IN (SELECT parent FROM course_instructor WHERE instructor = ? AND parenttype = 'LMS Course')
		OR "lms_course"."name" IN (SELECT course FROM lms_enrollment WHERE member = ?))`, user, user)
}

// chapterQueryConditions ports permissions.chapter_query_conditions.
func chapterQueryConditions(ctx context.Context, p *platform.Platform, a actor.Actor) sq.Sqlizer {
	if courseReadUnrestricted(ctx, p, a.User) {
		return nil
	}
	sub, args, _ := courseReadSQL(a.User).ToSql()
	return sq.Expr(`"course_chapter"."course" IN (SELECT "lms_course"."name" FROM lms_course WHERE `+sub+`)`, args...)
}

// chapterHasPermission ports permissions.chapter_has_permission.
func chapterHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	q := p.Model.DB(ctx)
	course := doc.Str("course")
	isNew := isNewDoc(doc)
	if course == "" {
		return isNew || courseReadUnrestricted(ctx, p, a.User)
	}
	stored := ""
	if !isNew {
		stored = scalar(ctx, q, `SELECT course FROM course_chapter WHERE name = $1`, doc.Name())
	}
	courses := []string{course}
	if stored != "" && stored != course {
		courses = append(courses, stored)
	}
	all := true
	for _, c := range courses {
		if !access.CanAuthorCourse(ctx, q, c, a.User) {
			all = false
			break
		}
	}
	if all {
		return true
	}
	if isReadPType(pt) {
		c := course
		if stored != "" {
			c = stored
		}
		return access.CanAccessCourse(ctx, q, c, a.User)
	}
	slog.Warn("Chapter authoring denied", "user", a.User, "chapter", doc.Name(), "course", course, "ptype", pt)
	return false
}

// lessonHasPermission ports course_lesson.has_permission.
func lessonHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	q := p.Model.DB(ctx)
	if !isReadPType(pt) {
		if a.HasAnyRole("Moderator", "Course Creator") {
			return true
		}
		return access.CanAccessLesson(ctx, p.Store, q, doc.Name(), a.User, true)
	}
	return access.CanAccessLesson(ctx, p.Store, q, doc.Name(), a.User, false)
}

// lessonQueryConditions ports course_lesson.get_permission_query_conditions.
func lessonQueryConditions(ctx context.Context, p *platform.Platform, a actor.Actor) sq.Sqlizer {
	if a.User == "Administrator" || a.HasRole("Moderator") {
		return nil
	}
	user := a.User
	if user == "" {
		user = "Guest"
	}
	conds := sq.Or{
		sq.Expr(`"course_lesson"."course" IN (SELECT parent FROM course_instructor WHERE instructor = ? AND parenttype = 'LMS Course')`, user),
		sq.Expr(`"course_lesson"."course" IN (SELECT course FROM lms_enrollment WHERE member = ?)`, user),
	}
	if access.GuestAccessAllowed(ctx, p.Store, p.Model.DB(ctx), user) {
		conds = append(conds, sq.Expr(`("course_lesson"."include_in_preview" = 1 AND "course_lesson"."course" IN (SELECT name FROM lms_course WHERE published = 1))`))
	}
	return conds
}

var courseRecordMemberFields = map[string]string{
	"LMS Course Progress":      "member",
	"LMS Video Watch Duration": "member",
}

// courseRecordHasPermission ports permissions.course_record_has_permission.
func courseRecordHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doctype, memberField string, doc document.Doc, pt perm.PType) bool {
	user := a.User
	if courseReadUnrestricted(ctx, p, user) {
		return true
	}
	q := p.Model.DB(ctx)
	var stored document.Doc
	if !isNewDoc(doc) {
		stored, _ = queryMap(ctx, q, `SELECT `+memberField+` AS member, course FROM `+schema.TableName(doctype)+` WHERE name = $1`, doc.Name())
	}
	source := doc
	if stored != nil {
		source = document.Doc{memberField: stored["member"], "course": stored["course"]}
	}
	if source.Str(memberField) == user && doc.Str(memberField) == user {
		return true
	}
	var course string
	if stored != nil {
		course = source.Str("course")
	} else {
		course = courseOfNewRecord(ctx, q, doc)
	}
	if course == "" && isNewDoc(doc) {
		return true
	}
	movedTo := ""
	if stored != nil && doc.Str("course") != course {
		movedTo = doc.Str("course")
	}
	if course != "" && access.CanAuthorCourse(ctx, q, course, user) && (movedTo == "" || access.CanAuthorCourse(ctx, q, movedTo, user)) {
		return true
	}
	slog.Warn("Course record denied", "user", user, "doctype", doctype, "name", doc.Name(), "course", course, "ptype", pt)
	return false
}

func courseOfNewRecord(ctx context.Context, q store.DB, doc document.Doc) string {
	if c := doc.Str("course"); c != "" {
		return c
	}
	if l := doc.Str("lesson"); l != "" {
		return scalar(ctx, q, `SELECT course FROM course_lesson WHERE name = $1`, l)
	}
	return ""
}

// courseRecordQueryConditions ports permissions.course_record_query_conditions.
func courseRecordQueryConditions(ctx context.Context, p *platform.Platform, a actor.Actor, doctype, memberField string) sq.Sqlizer {
	if courseReadUnrestricted(ctx, p, a.User) {
		return nil
	}
	t := schema.TableName(doctype)
	return sq.Expr(`("`+t+`"."`+memberField+`" = ? OR "`+t+`"."course" IN (SELECT parent FROM course_instructor WHERE instructor = ? AND parenttype = 'LMS Course'))`, a.User, a.User)
}

// lessonFileAccess grants private lesson media through the lesson gate, the
// counterpart of permissions.file_has_permission plus serve_resource's rule:
// instructor-field files only to course authors, other lesson files to anyone
// who can access the lesson.
func lessonFileAccess(ctx context.Context, p *platform.Platform, a actor.Actor, file document.Doc) bool {
	if file.Str("attached_to_doctype") != "Course Lesson" || file.Str("attached_to_name") == "" {
		return false
	}
	field := file.Str("attached_to_field")
	instructorOnly := field == "" || instructorFields[field]
	return access.CanAccessLesson(ctx, p.Store, p.Model.DB(ctx), file.Str("attached_to_name"), a.User, instructorOnly)
}
