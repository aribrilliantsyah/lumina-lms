package evaluation_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/common"
	"lms/internal/domain/evaluation"
)

func newEnv(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "evaluation", Register: evaluation.Register, Mount: evaluation.Mount})
}

func hasRole(env *apptest.Env, user, role string) bool {
	return common.UserHasRole(env.Ctx, env.P.Model.DB(env.Ctx), user, role)
}

// resetEvaluator gives evaluator one Monday 09-10 slot (fixture of test_evaluator_availability).
func resetEvaluator(t *testing.T, env *apptest.Env, evaluator string) string {
	t.Helper()
	slots := []any{map[string]any{"day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}}
	if env.Exists("Course Evaluator", evaluator) {
		_, err := env.P.Model.Update(env.Ctx, "Course Evaluator", evaluator, document.Doc{"schedule": slots, "unavailable_from": nil, "unavailable_to": nil})
		require.NoError(t, err)
	} else {
		env.Insert(t, document.Doc{"doctype": "Course Evaluator", "evaluator": evaluator, "schedule": slots})
	}
	return env.Get(t, "Course Evaluator", evaluator).Children("schedule")[0].Name()
}

func dropEvaluator(t *testing.T, env *apptest.Env, evaluator string, dropRole bool) {
	t.Helper()
	if env.Exists("Course Evaluator", evaluator) {
		require.NoError(t, env.P.Model.Delete(env.Ctx, "Course Evaluator", evaluator))
	}
	if dropRole {
		require.NoError(t, common.RemoveRole(env.Ctx, env.P, evaluator, common.RoleEvaluator))
	}
}

func days(t *testing.T, env *apptest.Env, evaluator string) []string {
	var out []string
	for _, r := range env.Get(t, "Course Evaluator", evaluator).Children("schedule") {
		out = append(out, r.Str("day"))
	}
	return out
}

const (
	evalU    = "availability-eval@example.com"
	otherU   = "availability-eval2@example.com"
	creatorU = "availability-cc@example.com"
	modU     = "availability-mod@example.com"
	plainMod = "availability-mod2@example.com"
	studentU = "availability-stu@example.com"
	freshU   = "availability-eval3@example.com"
)

func availabilityEnv(t *testing.T) *apptest.Env {
	env := newEnv(t)
	env.User(t, evalU, "Batch Evaluator", "LMS Student")
	env.User(t, otherU, "Batch Evaluator", "LMS Student")
	env.User(t, creatorU, "Course Creator")
	env.User(t, modU, "Moderator")
	env.User(t, plainMod, "Moderator")
	env.User(t, studentU, "LMS Student")
	env.User(t, freshU, "Batch Evaluator")
	return env
}

// TestEvaluatorAvailability ports lms/tests/security/test_evaluator_availability.py.
func TestEvaluatorAvailability(t *testing.T) {
	env := availabilityEnv(t)
	ev := env.Login(t, evalU)
	mod := env.Login(t, modU)
	slot := resetEvaluator(t, env, evalU)

	t.Run("own availability", func(t *testing.T) {
		var name any
		ev.Call(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": evalU, "day": "Tuesday", "start_time": "11:00:00", "end_time": "12:00:00"}, &name)
		require.IsType(t, float64(0), name)
		require.Contains(t, days(t, env, evalU), "Tuesday")
		ev.Call(t, "lms.lms.api.update_evaluator_slot", map[string]any{"evaluator": evalU, "slot": slot, "fieldname": "day", "value": "Friday"}, nil)
		require.Equal(t, "Friday", days(t, env, evalU)[0])
		ev.Call(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": evalU, "fieldname": "unavailable_from", "value": "2026-08-01"}, nil)
		require.Equal(t, "2026-08-01", dateStr(env.Get(t, "Course Evaluator", evalU)["unavailable_from"]))
		ev.Call(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": evalU, "fieldname": "unavailable_from", "value": nil}, nil)
		require.Nil(t, env.Get(t, "Course Evaluator", evalU)["unavailable_from"])
		ev.Call(t, "lms.lms.api.delete_evaluator_slot", map[string]any{"evaluator": evalU, "slot": slot}, nil)
		require.Equal(t, []string{"Tuesday"}, days(t, env, evalU))
	})

	slot = resetEvaluator(t, env, evalU)
	t.Run("writing someone else's calendar is refused", func(t *testing.T) {
		add := map[string]any{"evaluator": evalU, "day": "Wednesday", "start_time": "09:00:00", "end_time": "10:00:00"}
		env.Login(t, creatorU).Fail(t, "lms.lms.api.add_evaluator_slot", add, "PermissionError")
		env.Login(t, creatorU).Fail(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": evalU, "fieldname": "unavailable_to", "value": "2026-09-01"}, "PermissionError")
		env.Login(t, otherU).Fail(t, "lms.lms.api.add_evaluator_slot", add, "PermissionError")
		env.Login(t, studentU).Fail(t, "lms.lms.api.add_evaluator_slot", add, "PermissionError")
	})

	t.Run("moderator may edit anyone's availability", func(t *testing.T) {
		mod.Call(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": evalU, "day": "Saturday", "start_time": "09:00:00", "end_time": "10:00:00"}, nil)
		require.Contains(t, days(t, env, evalU), "Saturday")
	})

	t.Run("redirected writes", func(t *testing.T) {
		foreign := resetEvaluator(t, env, otherU)
		ev.Fail(t, "lms.lms.api.update_evaluator_slot", map[string]any{"evaluator": evalU, "slot": foreign, "fieldname": "day", "value": "Sunday"}, "PermissionError")
		ev.Fail(t, "lms.lms.api.delete_evaluator_slot", map[string]any{"evaluator": evalU, "slot": foreign}, "PermissionError")
	})

	t.Run("malformed input", func(t *testing.T) {
		ev.Fail(t, "lms.lms.api.update_evaluator_slot", map[string]any{"evaluator": evalU, "slot": slot, "fieldname": "parent", "value": "x"}, "ValidationError")
		ev.Fail(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": evalU, "fieldname": "evaluator", "value": "someone@else.com"}, "ValidationError")
		ev.Fail(t, "lms.lms.api.update_evaluator_slot", map[string]any{"evaluator": evalU, "slot": "does-not-exist", "fieldname": "day", "value": "Monday"}, "PermissionError")
		ev.Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": evalU, "day": "Noonday", "start_time": "09:00:00", "end_time": "10:00:00"}, "ValidationError")
		ev.Fail(t, "lms.lms.api.update_evaluator_slot", map[string]any{"evaluator": evalU, "slot": slot, "fieldname": "start_time", "value": "25:99"}, "ValidationError")
		ev.Fail(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": evalU, "fieldname": "unavailable_from", "value": "garbage"}, "ValidationError")
		for _, bad := range []any{[]any{"a"}, map[string]any{"b": 1}, 7, ""} {
			ev.Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": bad, "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}, "ValidationError")
		}
		for _, bad := range []any{"25:99", "not-a-time", "", nil, 7} {
			ev.Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": evalU, "day": "Monday", "start_time": bad, "end_time": "10:00:00"}, "ValidationError")
		}
	})

	t.Run("reading must not write", func(t *testing.T) {
		dropEvaluator(t, env, plainMod, true)
		var details map[string]any
		mod.Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": plainMod}, &details)
		require.False(t, env.Exists("Course Evaluator", plainMod))
		slots := details["slots"].(map[string]any)
		require.Equal(t, []any{}, slots["schedule"])
		require.Nil(t, slots["unavailable_from"])
		require.Nil(t, slots["unavailable_to"])

		env.Login(t, "Administrator").Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": plainMod}, nil)
		require.False(t, hasRole(env, plainMod, common.RoleEvaluator))

		dropEvaluator(t, env, freshU, false)
		env.Login(t, freshU).Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": freshU}, nil)
		require.False(t, env.Exists("Course Evaluator", freshU))

		db := env.P.Model.DB(env.Ctx)
		_, err := db.Exec(env.Ctx, `DELETE FROM google_calendar WHERE "user" = $1`, evalU)
		require.NoError(t, err)
		ev.Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": evalU}, nil)
		var n int
		require.NoError(t, db.QueryRow(env.Ctx, `SELECT count(*) FROM google_calendar WHERE "user" = $1`, evalU).Scan(&n))
		require.Zero(t, n)
	})

	t.Run("existing availability reads back for owner and moderator", func(t *testing.T) {
		resetEvaluator(t, env, evalU)
		for _, cl := range []*apptest.Client{ev, mod} {
			var details map[string]any
			cl.Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": evalU}, &details)
			sched := details["slots"].(map[string]any)["schedule"].([]any)
			require.Len(t, sched, 1)
			require.Equal(t, "Monday", sched[0].(map[string]any)["day"])
		}
	})

	t.Run("adding a slot creates the record and grants the role", func(t *testing.T) {
		dropEvaluator(t, env, plainMod, true)
		mod.Call(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": plainMod, "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}, nil)
		require.Equal(t, []string{"Monday"}, days(t, env, plainMod))
		require.True(t, hasRole(env, plainMod, common.RoleEvaluator))
	})

	t.Run("caller must already be an evaluator", func(t *testing.T) {
		st := env.Login(t, studentU)
		st.Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": studentU, "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}, "PermissionError")
		require.False(t, env.Exists("Course Evaluator", studentU))
		require.False(t, hasRole(env, studentU, common.RoleEvaluator))
		env.Login(t, creatorU).Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": creatorU, "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}, "PermissionError")
		st.Fail(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": studentU}, "PermissionError")
		st.Fail(t, "lms.lms.api.ensure_evaluator_calendar", nil, "PermissionError")
		ev.Fail(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": otherU}, "PermissionError")
	})

	t.Run("a write to a missing record is refused not created", func(t *testing.T) {
		dropEvaluator(t, env, plainMod, true)
		mod.Fail(t, "lms.lms.api.set_evaluator_unavailability", map[string]any{"evaluator": plainMod, "fieldname": "unavailable_from", "value": nil}, "DoesNotExistError")
		mod.Fail(t, "lms.lms.api.delete_evaluator_slot", map[string]any{"evaluator": plainMod, "slot": 1}, "DoesNotExistError")
		require.False(t, env.Exists("Course Evaluator", plainMod))
		mod.Fail(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": "no-such-user@example.com", "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}, "DoesNotExistError")
	})

	t.Run("ensure calendar is idempotent", func(t *testing.T) {
		var a, b string
		ev.Call(t, "lms.lms.api.ensure_evaluator_calendar", nil, &a)
		ev.Call(t, "lms.lms.api.ensure_evaluator_calendar", nil, &b)
		require.Equal(t, evalU, a)
		require.Equal(t, a, b)
		var details map[string]any
		ev.Call(t, "lms.lms.api.get_evaluator_details", map[string]any{"evaluator": evalU}, &details)
		require.Equal(t, a, details["calendar"])
		require.Nil(t, details["is_authorized"])
	})
}

// TestEvaluatorSelfGrant ports lms/tests/security/test_evaluator_self_grant.py.
func TestEvaluatorSelfGrant(t *testing.T) {
	env := newEnv(t)
	const (
		cc       = "self-grant-cc@example.com"
		be       = "self-grant-be@example.com"
		mod      = "self-grant-mod@example.com"
		stu      = "self-grant-stu@example.com"
		outsider = "self-grant-outsider@example.com"
		target   = "self-grant-target@example.com"
	)
	env.User(t, cc, "Course Creator")
	env.User(t, be, "Batch Evaluator")
	env.User(t, mod, "Moderator")
	env.User(t, stu, "LMS Student")
	env.User(t, outsider, "LMS Student")
	env.User(t, target, "Batch Evaluator")
	env.Insert(t, document.Doc{"doctype": "Course Evaluator", "evaluator": target})

	for _, u := range []string{cc, be} {
		cl := env.Login(t, u)
		cl.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Course Evaluator", "evaluator": u}}, "PermissionError")
		cl.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Course Evaluator", "evaluator": outsider}}, "PermissionError")
		cl.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "Course Evaluator", "name": target, "fieldname": "unavailable_from", "value": "2030-01-01"}, "PermissionError")
		cl.Fail(t, "frappe.client.delete", map[string]any{"doctype": "Course Evaluator", "name": target}, "PermissionError")
		var names []map[string]any
		cl.Call(t, "frappe.client.get_list", map[string]any{"doctype": "Course Evaluator", "fields": []string{"name"}}, &names)
		require.Contains(t, names, map[string]any{"name": target})
	}
	require.False(t, hasRole(env, outsider, common.RoleEvaluator))
	require.Nil(t, env.Get(t, "Course Evaluator", target)["unavailable_from"])
	require.True(t, env.Exists("Course Evaluator", target))
	require.True(t, hasRole(env, target, common.RoleEvaluator))

	st := env.Login(t, stu)
	st.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Course Evaluator", "evaluator": stu}}, "PermissionError")
	st.Fail(t, "frappe.client.get", map[string]any{"doctype": "Course Evaluator", "name": target}, "PermissionError")

	env.Login(t, be).Call(t, "lms.lms.api.add_evaluator_slot", map[string]any{"evaluator": be, "day": "Monday", "start_time": "10:00:00", "end_time": "11:00:00"}, nil)
	require.True(t, env.Exists("Course Evaluator", be))

	m := env.Login(t, mod)
	m.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Course Evaluator", "evaluator": outsider}}, nil)
	require.True(t, hasRole(env, outsider, common.RoleEvaluator))
	m.Call(t, "frappe.client.set_value", map[string]any{"doctype": "Course Evaluator", "name": target, "fieldname": "unavailable_from", "value": "2030-01-01"}, nil)
	require.Equal(t, "2030-01-01", dateStr(env.Get(t, "Course Evaluator", target)["unavailable_from"]))
	m.Call(t, "frappe.client.delete", map[string]any{"doctype": "Course Evaluator", "name": target}, nil)
	require.False(t, env.Exists("Course Evaluator", target))
	require.False(t, hasRole(env, target, common.RoleEvaluator))
}

func dateStr(v any) string {
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}
