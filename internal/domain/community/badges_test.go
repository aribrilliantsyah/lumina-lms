package community_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/model"
)

func badge(title string, enabled int, extra document.Doc) document.Doc {
	d := document.Doc{"doctype": "LMS Badge", "title": title, "event": "New", "reference_doctype": "User",
		"user_field": "email", "condition": "doc.enabled", "image": "/assets/lms/images/badge.png",
		"description": "A badge", "enabled": enabled}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

// Port of lms/tests/security/test_disabled_badge_assignment.py.
func TestDisabledBadgeAssignment(t *testing.T) {
	env := newEnv(t)
	student := env.User(t, "bstud@x.com", "LMS Student")
	enabled := env.Insert(t, badge("Enabled Badge", 1, document.Doc{"event": "Value Change"})).Name()
	disabled := env.Insert(t, badge("Disabled Badge", 0, nil)).Name()

	assign := func(b, as string) (document.Doc, error) {
		ctx := actor.With(t.Context(), actor.Actor{User: as, Roles: []string{"All", "LMS Student"}})
		if as == "Administrator" {
			ctx = env.Ctx
		}
		return env.P.Model.Insert(ctx, document.Doc{"doctype": "LMS Badge Assignment", "badge": b, "member": student,
			"issued_on": time.Now().Format("2006-01-02")})
	}
	for _, caller := range []string{student, "Administrator"} {
		_, err := assign(disabled, caller)
		require.Error(t, err, caller)
		require.Contains(t, err.Error(), "is disabled", caller)
	}
	doc, err := assign(enabled, student)
	require.NoError(t, err)
	require.NotEmpty(t, doc.Name())

	_, err = env.P.Model.Update(env.Ctx, "LMS Badge Assignment", doc.Name(), document.Doc{"badge": disabled})
	require.Error(t, err)
	require.Contains(t, err.Error(), "is disabled")

	var badges []map[string]any
	env.Login(t, student).Call(t, "lms.lms.api.get_badges", map[string]any{"member": student}, &badges)
	require.Len(t, badges, 1)
	require.Equal(t, enabled, badges[0]["badge"])
}

func TestBadgeAwardAndManualAssignment(t *testing.T) {
	env := newEnv(t)
	// "New" badge on User is awarded by the wildcard on_change hook.
	env.Insert(t, badge("Welcome", 1, document.Doc{"grant_only_once": 1}))
	u := env.User(t, "new@x.com", "LMS Student")
	n, err := env.P.Store.Count(env.Ctx, env.P.Pool, storeQuery("LMS Badge Assignment", "member", u))
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, err = env.P.Model.Insert(env.Ctx, badge("Broken", 1, document.Doc{"condition": "doc.enabled =="}))
	require.ErrorContains(t, err, "valid python code")
	_, err = env.P.Model.Insert(env.Ctx, badge("Broken JSON", 1, document.Doc{"event": "Manual Assignment", "condition": "{bad"}))
	require.ErrorContains(t, err, "valid JSON")

	manual := env.Insert(t, badge("Manual", 1, document.Doc{"event": "Manual Assignment", "condition": `{"enabled": 1, "name": "new@x.com"}`})).Name()
	env.User(t, "mod@x.com", "Moderator")
	stu := env.Login(t, u)
	stu.Fail(t, "lms.lms.doctype.lms_badge.lms_badge.assign_badge", map[string]any{"badge_name": manual}, "PermissionError")
	var out string
	env.Login(t, "mod@x.com").Call(t, "lms.lms.doctype.lms_badge.lms_badge.assign_badge", map[string]any{"badge_name": manual}, &out)
	require.Equal(t, "success", out)

	// a student cannot hand themselves a manual badge
	_, err = env.P.Model.Insert(model.Sudo(actor.With(t.Context(), actor.Actor{User: u, Roles: []string{"All", "LMS Student"}})),
		document.Doc{"doctype": "LMS Badge Assignment", "badge": manual, "member": u})
	require.ErrorContains(t, err, "must be an Admin")
}
