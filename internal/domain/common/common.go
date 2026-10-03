// Package common holds helpers shared by every LMS domain package
// (ports of the small role/utility helpers in lms/lms/utils.py).
package common

import (
	"context"
	"strings"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
	"lms/internal/store"
)

// Role names.
const (
	RoleModerator     = "Moderator"
	RoleInstructor    = "Course Creator"
	RoleEvaluator     = "Batch Evaluator"
	RoleStudent       = "LMS Student"
	RoleSystemManager = "System Manager"
)

// Ctx returns the request context.
func Ctx(c *echo.Context) context.Context { return c.Request().Context() }

// Actor returns the request actor.
func Actor(c *echo.Context) actor.Actor { return actor.From(c.Request().Context()) }

// IsModerator: Moderator or System Manager/Administrator.
func IsModerator(a actor.Actor) bool {
	return a.IsAdmin() || a.HasAnyRole(RoleModerator)
}

// IsInstructorRole: has Course Creator.
func IsInstructorRole(a actor.Actor) bool { return a.HasAnyRole(RoleInstructor) }

// IsEvaluator: has Batch Evaluator.
func IsEvaluator(a actor.Actor) bool { return a.HasAnyRole(RoleEvaluator) }

// IsStaff: moderator, instructor or evaluator.
func IsStaff(a actor.Actor) bool {
	return IsModerator(a) || a.HasAnyRole(RoleInstructor, RoleEvaluator)
}

// OnlyFor returns PermissionError unless a has one of roles (System Manager / Administrator always pass).
func OnlyFor(a actor.Actor, roles ...string) error {
	if a.IsAdmin() || a.HasAnyRole(roles...) {
		return nil
	}
	return compat.Permission("You do not have permission to access this resource")
}

// RolesOf loads roles of any user (not the actor).
func RolesOf(ctx context.Context, q store.DB, user string) []string {
	rows, err := q.Query(ctx, "SELECT role FROM has_role WHERE parent = $1 AND parenttype = 'User'", user)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r *string
		if rows.Scan(&r) == nil && r != nil {
			out = append(out, *r)
		}
	}
	return out
}

// UserHasRole checks whether user has role.
func UserHasRole(ctx context.Context, q store.DB, user, role string) bool {
	var n int
	_ = q.QueryRow(ctx, "SELECT count(*) FROM has_role WHERE parent = $1 AND parenttype = 'User' AND role = $2", user, role).Scan(&n)
	return n > 0
}

// AddRole grants role to user (idempotent).
func AddRole(ctx context.Context, p *platform.Platform, user, role string) error {
	q := p.Model.DB(ctx)
	if UserHasRole(ctx, q, user, role) {
		return nil
	}
	_, err := q.Exec(ctx, `INSERT INTO has_role(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, role)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0,
		  (SELECT coalesce(max(idx),0)+1 FROM has_role WHERE parent = $2), $2, 'User', 'roles', $3)`,
		store.RandomHash(10), user, role)
	return err
}

// RemoveRole revokes role from user.
func RemoveRole(ctx context.Context, p *platform.Platform, user, role string) error {
	_, err := p.Model.DB(ctx).Exec(ctx, "DELETE FROM has_role WHERE parent = $1 AND parenttype = 'User' AND role = $2", user, role)
	return err
}

// IsCourseInstructor: user is listed in the course's instructors child table.
func IsCourseInstructor(ctx context.Context, q store.DB, course, user string) bool {
	var n int
	_ = q.QueryRow(ctx, `SELECT count(*) FROM course_instructor WHERE parenttype = 'LMS Course' AND parent = $1 AND instructor = $2`, course, user).Scan(&n)
	return n > 0
}

// IsEnrolled: user has an LMS Enrollment for course.
func IsEnrolled(ctx context.Context, q store.DB, course, user string) bool {
	var n int
	_ = q.QueryRow(ctx, `SELECT count(*) FROM lms_enrollment WHERE course = $1 AND member = $2`, course, user).Scan(&n)
	return n > 0
}

// Setting reads one LMS Settings field.
func Setting(ctx context.Context, p *platform.Platform, field string) any {
	v, _ := p.Store.SingleValue(ctx, p.Model.DB(ctx), "LMS Settings", field)
	return v
}

// SettingBool reads one LMS Settings Check field.
func SettingBool(ctx context.Context, p *platform.Platform, field string) bool {
	return compat.Truthy(Setting(ctx, p, field))
}

// UserFields loads basic user details keyed by name.
func UserFields(ctx context.Context, p *platform.Platform, users []string, fields ...string) map[string]document.Doc {
	out := map[string]document.Doc{}
	if len(users) == 0 {
		return out
	}
	if len(fields) == 0 {
		fields = []string{"name", "full_name", "user_image"}
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: fields,
		Filters: []store.Filter{{Field: "name", Op: "in", Value: toAny(users)}}})
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.Name()] = r
	}
	return out
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// LMSRoute returns "/<lms_path>/<path>".
func LMSRoute(p *platform.Platform, path string) string {
	path = strings.TrimLeft(path, "/")
	if path == "" {
		return "/" + p.Cfg.LMSPath
	}
	return "/" + p.Cfg.LMSPath + "/" + path
}

// Sudo returns a context that bypasses permissions.
func Sudo(ctx context.Context) context.Context { return sudo(ctx) }
