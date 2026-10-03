package course

import (
	"context"
	"log/slog"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
)

// courseRecordMemberFields is permissions.COURSE_RECORD_MEMBER_FIELDS. LMS Course
// Review has no member field; its controller keys on owner, so the rule does too.
var courseRecordMemberFields = map[string]string{
	"LMS Course Progress":      "member",
	"LMS Video Watch Duration": "member",
	"LMS Course Review":        "owner",
}

// isReadPType is permissions.COURSE_READ_PTYPES.
func isReadPType(pt perm.PType) bool {
	return pt == perm.Read || pt == perm.Select || pt == perm.Print
}

func registerPerms(p *platform.Platform) {
	p.Perm.RegisterHasPermission("LMS Course", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return courseHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Course", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if courseReadUnrestricted(ctx, p, a.User) {
			return nil, nil
		}
		return courseReadSQL(a.User), nil
	})
	for dt, field := range courseRecordMemberFields {
		dt, field := dt, field
		p.Perm.RegisterHasPermission(dt, func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
			return courseRecordHasPermission(ctx, p, a, dt, field, doc, pt)
		})
		p.Perm.RegisterQueryCondition(dt, func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
			return courseRecordQueryConditions(ctx, p, a, dt, field), nil
		})
	}
}

// courseReadUnrestricted is `_course_read_condition(user) is None`.
func courseReadUnrestricted(ctx context.Context, p *platform.Platform, user string) bool {
	q := db(ctx, p)
	return access.IsSiteAdmin(ctx, q, user) || access.HasModeratorRole(ctx, q, user)
}

// courseReadSQL is `_course_read_condition` on the "lms_course" table.
func courseReadSQL(user string) sq.Sqlizer {
	return sq.Expr(`("lms_course"."published" = 1
		OR "lms_course"."name" IN (SELECT parent FROM course_instructor WHERE instructor = ? AND parenttype = 'LMS Course')
		OR "lms_course"."name" IN (SELECT course FROM lms_enrollment WHERE member = ?))`, user, user)
}

// courseHasPermission ports permissions.course_has_permission.
func courseHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if isNewDoc(doc) {
		// Creation stays governed by the DocPerm grant.
		return true
	}
	q := db(ctx, p)
	if isReadPType(pt) {
		return access.CanAccessCourse(ctx, q, doc.Name(), a.User)
	}
	if access.CanAuthorCourse(ctx, q, doc.Name(), a.User) {
		return true
	}
	slog.Warn("Course authoring denied", "user", a.User, "course", doc.Name(), "ptype", pt)
	return false
}

// courseRecordHasPermission ports permissions.course_record_has_permission.
func courseRecordHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doctype, memberField string, doc document.Doc, pt perm.PType) bool {
	user := a.User
	if courseReadUnrestricted(ctx, p, user) {
		return true
	}
	q := db(ctx, p)
	isNew := isNewDoc(doc)
	var stored document.Doc
	if !isNew {
		// A saved row is judged by its STORED values.
		stored, _ = queryMap(ctx, q, `SELECT `+memberField+` AS member, course FROM `+schema.TableName(doctype)+` WHERE name = $1`, doc.Name())
	}
	source := doc
	if stored != nil {
		source = document.Doc{memberField: stored["member"], "course": stored["course"]}
	}
	if source.Str(memberField) == user && doc.Str(memberField) == user {
		return true
	}
	course := ""
	if stored != nil {
		course = source.Str("course")
	} else {
		course = courseOfNewRecord(ctx, p, doc)
	}
	if course == "" && isNew {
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

func courseOfNewRecord(ctx context.Context, p *platform.Platform, doc document.Doc) string {
	if c := doc.Str("course"); c != "" {
		return c
	}
	if l := doc.Str("lesson"); l != "" {
		return scalar(ctx, db(ctx, p), `SELECT course FROM course_lesson WHERE name = $1`, l)
	}
	return ""
}

// courseRecordQueryConditions ports permissions.course_record_query_conditions.
func courseRecordQueryConditions(ctx context.Context, p *platform.Platform, a actor.Actor, doctype, memberField string) sq.Sqlizer {
	if memberField == "" {
		return sq.Expr("1 = 0")
	}
	if courseReadUnrestricted(ctx, p, a.User) {
		return nil
	}
	t := schema.TableName(doctype)
	return sq.Expr(`("`+t+`"."`+memberField+`" = ? OR "`+t+`"."course" IN (SELECT parent FROM course_instructor WHERE instructor = ? AND parenttype = 'LMS Course'))`, a.User, a.User)
}
