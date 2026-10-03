package community_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/domain"
	"lms/internal/domain/community"
)

func newEnv(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "community", Register: community.Register, Mount: community.Mount})
}

func TestMembersAndRoles(t *testing.T) {
	env := newEnv(t)
	env.User(t, "mod@x.com", "Moderator")
	env.User(t, "s@x.com", "LMS Student")
	mod := env.Login(t, "mod@x.com")
	stu := env.Login(t, "s@x.com")

	stu.Fail(t, "lms.lms.api.get_members", nil, "PermissionError")
	stu.Fail(t, "lms.lms.api.save_role", map[string]any{"user": "s@x.com", "role": "Moderator", "value": 1}, "PermissionError")

	var members []map[string]any
	mod.Call(t, "lms.lms.api.get_members", map[string]any{"search": "s@x"}, &members)
	require.Len(t, members, 1)
	require.Equal(t, "s@x.com", members[0]["name"])
	require.Equal(t, []any{"LMS Student"}, members[0]["roles"])
	require.Contains(t, members[0], "last_active")
	mod.Fail(t, "lms.lms.api.get_members", map[string]any{"role": "System Manager"}, "ValidationError")

	mod.Call(t, "lms.lms.api.save_role", map[string]any{"user": "s@x.com", "role": "Batch Evaluator", "value": 1}, nil)
	require.True(t, env.Exists("Course Evaluator", "s@x.com"))
	mod.Fail(t, "lms.lms.api.save_role", map[string]any{"user": "s@x.com", "role": "System Manager", "value": 1}, "PermissionError")

	var member map[string]any
	mod.Call(t, "lms.lms.api.get_member", map[string]any{"member": "s@x.com"}, &member)
	require.Equal(t, []any{"Batch Evaluator", "LMS Student"}, member["roles"])
	mod.Fail(t, "lms.lms.api.get_member", map[string]any{"member": "Administrator"}, "ValidationError")
	mod.Fail(t, "lms.lms.api.get_member", map[string]any{"member": "nobody@x.com"}, "DoesNotExistError")

	var roles map[string]any
	mod.Call(t, "lms.lms.utils.get_roles", map[string]any{"name": "s@x.com"}, &roles)
	require.Equal(t, map[string]any{"moderator": false, "course_creator": false, "batch_evaluator": true, "lms_student": true}, roles)

	var found []map[string]any
	mod.Call(t, "lms.lms.api.search_users_by_role", map[string]any{"txt": "s@", "roles": `["Batch Evaluator"]`}, &found)
	require.Len(t, found, 1)
	require.Equal(t, "s@x.com", found[0]["value"])
	mod.Fail(t, "lms.lms.api.search_users_by_role", map[string]any{"roles": []string{"System Manager"}}, "ValidationError")

	mod.Call(t, "lms.lms.api.save_role", map[string]any{"user": "s@x.com", "role": "Batch Evaluator", "value": 0}, nil)
	require.False(t, env.Exists("Course Evaluator", "s@x.com"))

	mod.Fail(t, "lms.lms.api.delete_member", map[string]any{"user": "mod@x.com"}, "PermissionError")
	mod.Call(t, "lms.lms.api.delete_member", map[string]any{"user": "s@x.com"}, nil)
	require.False(t, env.Exists("User", "s@x.com"))
}
