package community

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// lmsRoles mirrors LMS_ROLES in lms/lms/utils.py (order matters for member_roles).
var lmsRoles = []string{common.RoleModerator, common.RoleInstructor, common.RoleEvaluator, common.RoleStudent}

// membersPageLength matches MEMBERS_PAGE_LENGTH (SETTINGS_PAGE_LENGTH in the SPA).
const membersPageLength = 13

// memberFields is MEMBER_FIELDS minus last_active, which the User schema here
// tracks as last_login (see withLastActive).
var memberFields = []string{"name", "full_name", "user_image", "username", "last_login"}

// withLastActive renames last_login to Frappe's last_active key.
func withLastActive(d document.Doc) document.Doc {
	d["last_active"] = d["last_login"]
	delete(d, "last_login")
	return d
}

func registerMembers(p *platform.Platform) {
	r := p.Methods
	r.Add("lms.lms.api.get_member", func(c *echo.Context, a compat.Args) (any, error) { return getMember(c, p, a) })
	r.Add("lms.lms.api.get_members", func(c *echo.Context, a compat.Args) (any, error) { return getMembers(c, p, a) })
	r.Add("lms.lms.api.save_role", func(c *echo.Context, a compat.Args) (any, error) { return saveRole(c, p, a) })
	r.Add("lms.lms.api.delete_member", func(c *echo.Context, a compat.Args) (any, error) { return deleteMember(c, p, a) })
	r.Add("lms.lms.api.search_users_by_role", func(c *echo.Context, a compat.Args) (any, error) { return searchUsersByRole(c, p, a) })
	r.Add("lms.lms.utils.get_roles", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator, common.RoleEvaluator); err != nil {
			return nil, err
		}
		name := a.String("name")
		q := p.Model.DB(ctx)
		return map[string]any{
			"moderator":       common.UserHasRole(ctx, q, name, common.RoleModerator),
			"course_creator":  common.UserHasRole(ctx, q, name, common.RoleInstructor),
			"batch_evaluator": common.UserHasRole(ctx, q, name, common.RoleEvaluator),
			"lms_student":     common.UserHasRole(ctx, q, name, common.RoleStudent),
		}, nil
	})
}

// memberRoles ports member_roles: the user's LMS roles in LMS_ROLES order.
func memberRoles(ctx context.Context, p *platform.Platform, user string) []string {
	have := common.RolesOf(ctx, p.Model.DB(ctx), user)
	out := []string{}
	for _, r := range lmsRoles {
		if slices.Contains(have, r) {
			out = append(out, r)
		}
	}
	return out
}

func getMember(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
		return nil, err
	}
	member, ok := a["member"].(string)
	if !ok {
		return nil, compat.Validation("Invalid member.")
	}
	member = strings.TrimSpace(member)
	if member == "" || member == "Administrator" || member == "Guest" {
		return nil, compat.Validation("Invalid member.")
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: memberFields,
		Filters: store.Eq(map[string]any{"name": member}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, compat.NotFound("Member %s does not exist.", member)
	}
	row := withLastActive(rows[0])
	row["roles"] = memberRoles(ctx, p, row.Name())
	return row, nil
}

func getMembers(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
		return nil, err
	}
	role := "All"
	if a.Has("role") {
		s, ok := a["role"].(string)
		if !ok {
			return nil, compat.Validation("Invalid role filter.")
		}
		role = s
	}
	if role != "All" && !slices.Contains(lmsRoles, role) {
		return nil, compat.Validation("Invalid role filter.")
	}
	search := ""
	if a.Has("search") {
		s, ok := a["search"].(string)
		if !ok {
			return nil, compat.Validation("Invalid search query.")
		}
		search = s
	}
	q := p.Model.DB(ctx)
	filters := []store.Filter{
		{Field: "enabled", Op: "=", Value: 1},
		{Field: "name", Op: "not in", Value: []any{"Administrator", "Guest"}},
	}
	if role != "All" {
		users, err := p.Store.Pluck(ctx, q, "Has Role", "parent", store.Eq(map[string]any{"role": role, "parenttype": "User"}))
		if err != nil {
			return nil, err
		}
		if len(users) == 0 {
			return []any{}, nil
		}
		filters = append(filters, store.Filter{Field: "name", Op: "in", Value: toAny(users)})
	}
	var or []store.Filter
	if search != "" {
		or = []store.Filter{{Field: "full_name", Op: "like", Value: "%" + search + "%"}, {Field: "email", Op: "like", Value: "%" + search + "%"}}
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: memberFields, Filters: filters, OrFilters: or,
		OrderBy: "creation desc", Limit: membersPageLength, Start: a.Int("start", 0)})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		withLastActive(r)
		r["roles"] = memberRoles(ctx, p, r.Name())
	}
	return rows, nil
}

func saveRole(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
		return nil, err
	}
	user, role := a.String("user"), a.String("role")
	if !slices.Contains(lmsRoles, role) {
		return nil, compat.Permission("You do not have permission to modify this role.")
	}
	grant := a.Bool("value")
	err := p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		if grant {
			if err := common.AddRole(ctx, p, user, role); err != nil {
				return err
			}
		} else if err := common.RemoveRole(ctx, p, user, role); err != nil {
			return err
		}
		if role == common.RoleEvaluator {
			return syncCourseEvaluator(ctx, p, user, grant)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return true, nil
}

// syncCourseEvaluator ports the Course Evaluator half of save_evaluator_role.
func syncCourseEvaluator(ctx context.Context, p *platform.Platform, user string, grant bool) error {
	q := p.Model.DB(ctx)
	n, err := p.Store.Count(ctx, q, store.ListQuery{Doctype: "Course Evaluator", Filters: store.Eq(map[string]any{"evaluator": user})})
	if err != nil {
		return err
	}
	if grant {
		if n > 0 {
			return nil
		}
		_, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "Course Evaluator", "evaluator": user})
		if compat.IsExc(err, "DuplicateEntryError") {
			return nil
		}
		return err
	}
	if n == 0 {
		return nil
	}
	_, err = q.Exec(ctx, `DELETE FROM course_evaluator WHERE evaluator = $1`, user)
	return err
}

func deleteMember(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	ac := common.Actor(c)
	if err := common.OnlyFor(ac, common.RoleModerator); err != nil {
		return nil, err
	}
	user, ok := a["user"].(string)
	if !ok {
		return nil, compat.Validation("user must be a string")
	}
	if user == "Administrator" || user == "Guest" || user == ac.User {
		return nil, compat.Permission("This user cannot be deleted.")
	}
	if ok, _ := p.Store.Exists(ctx, p.Model.DB(ctx), "User", user); !ok {
		return nil, compat.Validation("User %s does not exist.", user)
	}
	if err := p.Model.Delete(model.Sudo(ctx), "User", user); err != nil {
		return nil, err
	}
	return true, nil
}

// stringList accepts a JSON list or a JSON-encoded string of a list.
func stringList(a compat.Args, key string) ([]string, error) {
	v, ok := a[key]
	if !ok || v == nil {
		return nil, nil
	}
	if s, ok := v.(string); ok {
		if s == "" {
			return nil, nil
		}
		var out []string
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			return nil, compat.Validation("Invalid %s", key)
		}
		return out, nil
	}
	var out []string
	if err := a.JSON(key, &out); err != nil {
		return nil, compat.Validation("Invalid %s", key)
	}
	return out, nil
}

func searchUsersByRole(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if err := common.OnlyFor(common.Actor(c), common.RoleModerator, common.RoleInstructor, common.RoleEvaluator); err != nil {
		return nil, err
	}
	roles, err := stringList(a, "roles")
	if err != nil {
		return nil, err
	}
	if len(roles) == 0 {
		return []any{}, nil
	}
	names, err := stringList(a, "names")
	if err != nil {
		return nil, err
	}
	var invalid []string
	for _, r := range roles {
		if !slices.Contains(lmsRoles, r) {
			invalid = append(invalid, r)
		}
	}
	if len(invalid) > 0 {
		return nil, compat.Validation("Cannot search for roles: %s", strings.Join(invalid, ", "))
	}
	q := p.Model.DB(ctx)
	users, err := p.Store.Pluck(ctx, q, "Has Role", "parent", []store.Filter{
		{Field: "role", Op: "in", Value: toAny(roles)}, {Field: "parenttype", Op: "=", Value: "User"}})
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return []any{}, nil
	}
	filters := []store.Filter{
		{Field: "name", Op: "in", Value: toAny(users)},
		{Field: "name", Op: "not in", Value: []any{"Administrator", "Guest"}},
		{Field: "enabled", Op: "=", Value: 1},
	}
	var or []store.Filter
	limit := a.Int("page_length", 10)
	if len(names) > 0 {
		filters = append(filters, store.Filter{Field: "name", Op: "in", Value: toAny(names)})
		limit = len(names)
	} else {
		txt := "%" + a.String("txt") + "%"
		or = []store.Filter{{Field: "full_name", Op: "like", Value: txt}, {Field: "name", Op: "like", Value: txt}}
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: []string{"name", "full_name", "user_image"},
		Filters: filters, OrFilters: or, Limit: limit, OrderBy: "full_name asc"})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		label := r.Str("full_name")
		if label == "" {
			label = r.Name()
		}
		out = append(out, map[string]any{"value": r.Name(), "description": label, "label": label, "user_image": r["user_image"]})
	}
	return out, nil
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func userOf(ctx context.Context) string { return actor.From(ctx).User }
