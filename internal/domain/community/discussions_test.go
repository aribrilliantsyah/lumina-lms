package community_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

// Port of lms/tests/security/test_profile_details.py.
func TestProfileDetails(t *testing.T) {
	env := newEnv(t)
	member := env.User(t, "profile-member@x.com", "LMS Student")
	roleless := env.User(t, "profile-roleless@x.com")
	moderator := env.User(t, "profile-moderator@x.com", "Moderator")
	admin := env.User(t, "profile-admin@x.com", "System Manager", "LMS Student")
	// the User before_insert hook grants LMS Student; strip it so "no LMS role" means none
	_, err := env.P.Pool.Exec(env.Ctx, `DELETE FROM has_role WHERE parent = $1`, roleless)
	require.NoError(t, err)
	for u, name := range map[string]string{member: "profilemember", roleless: "profileroleless", moderator: "profilemoderator", admin: "profileadmin"} {
		_, err := env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET username = $1 WHERE name = $2`, name, u)
		require.NoError(t, err)
	}
	const method = "lms.lms.api.get_profile_details"
	var d map[string]any

	// a user without an LMS role can load their own profile
	env.Login(t, roleless).Call(t, method, map[string]any{"username": "profileroleless"}, &d)
	require.Equal(t, roleless, d["name"])

	mem := env.Login(t, member)
	mem.Call(t, method, map[string]any{"username": "profileroleless"}, &d)
	require.Equal(t, roleless, d["name"])

	// same refusal for real and made-up usernames
	rl := env.Login(t, roleless)
	rl.Fail(t, method, map[string]any{"username": "profilemember"}, "PermissionError")
	rl.Fail(t, method, map[string]any{"username": "no-such-username-at-all"}, "PermissionError")

	mem.Fail(t, method, map[string]any{"username": "no-such-username-at-all"}, "DoesNotExistError")
	for _, bad := range []any{[]string{"a"}, map[string]any{"b": 1}, 7, "", "   "} {
		mem.Fail(t, method, map[string]any{"username": bad}, "ValidationError")
	}

	mem.Call(t, method, map[string]any{"username": "profileadmin"}, &d)
	require.NotContains(t, d["roles"], "System Manager")
	require.Contains(t, d["roles"], "LMS Student")
	require.NotNil(t, d["stats"])
	require.Nil(t, d["enrolled_courses"])

	env.Login(t, admin).Call(t, method, map[string]any{"username": "profileadmin"}, &d)
	require.Contains(t, d["roles"], "System Manager")
	require.NotNil(t, d["enrolled_courses"])
	env.Login(t, moderator).Call(t, method, map[string]any{"username": "profileadmin"}, &d)
	require.Contains(t, d["roles"], "System Manager")
	require.NotNil(t, d["enrolled_courses"])

	require.Equal(t, 401, env.Guest().Post(method, map[string]any{"username": "profileadmin"}).Status)
}

func batchFixture(t *testing.T, env interface {
	Insert(*testing.T, document.Doc) document.Doc
}) string {
	return env.Insert(t, document.Doc{"doctype": "LMS Batch", "title": "Batch One", "start_date": "2026-10-01", "end_date": "2026-12-01",
		"start_time": "09:00:00", "end_time": "10:00:00", "timezone": "Asia/Jakarta", "description": "d", "batch_details": "d",
		"instructors": []any{map[string]any{"instructor": "Administrator"}}}).Name()
}

func TestDiscussionsAndAnnouncements(t *testing.T) {
	env := newEnv(t)
	stu := env.User(t, "stu@x.com", "LMS Student")
	other := env.User(t, "other@x.com", "LMS Student")
	batch := batchFixture(t, env)
	env.Insert(t, document.Doc{"doctype": "LMS Batch Enrollment", "batch": batch, "member": stu})
	cl := env.Login(t, stu)
	oc := env.Login(t, other)

	var topic map[string]any
	cl.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Discussion Topic",
		"reference_doctype": "LMS Batch", "reference_docname": batch, "title": "Question"}}, &topic)
	cl.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Discussion Reply",
		"topic": topic["name"], "reply": `<p>Hi <span class="mention" data-id="Administrator">@Admin</span></p>`}}, nil)
	oc.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "Discussion Reply",
		"topic": topic["name"], "reply": "intruder"}}, "ValidationError")

	var topics []map[string]any
	cl.Call(t, "lms.lms.utils.get_discussion_topics", map[string]any{"doctype": "LMS Batch", "docname": batch}, &topics)
	require.Len(t, topics, 1)
	require.Equal(t, float64(0), topics[0]["reply_count"])
	require.Equal(t, "stu", topics[0]["user"].(map[string]any)["full_name"])
	oc.Fail(t, "lms.lms.utils.get_discussion_topics", map[string]any{"doctype": "LMS Batch", "docname": batch}, "ValidationError")

	var replies []map[string]any
	cl.Call(t, "lms.lms.utils.get_discussion_replies", map[string]any{"topic": topic["name"]}, &replies)
	require.Len(t, replies, 1)
	require.Contains(t, replies[0], "user")
	oc.Fail(t, "lms.lms.utils.get_discussion_replies", map[string]any{"topic": topic["name"]}, "ValidationError")

	// the batch instructor gets an Alert and the mentioned user a Mention
	n, err := env.P.Store.Count(env.Ctx, env.P.Pool, storeQuery("Notification Log", "for_user", "Administrator"))
	require.NoError(t, err)
	require.Equal(t, int64(2), n)

	var single map[string]any
	cl.Call(t, "lms.lms.utils.get_discussion_topics", map[string]any{"doctype": "LMS Batch", "docname": batch, "single_thread": true}, &single)
	require.Equal(t, topic["name"], single["name"])

	env.Insert(t, document.Doc{"doctype": "Communication", "subject": "Welcome", "content": "<p>hello</p>", "sender": "Administrator",
		"reference_doctype": "LMS Batch", "reference_name": batch, "communication_date": "2026-10-02 10:00:00"})
	var ann []map[string]any
	cl.Call(t, "lms.lms.api.get_announcements", map[string]any{"batch": batch}, &ann)
	require.Len(t, ann, 1)
	require.Equal(t, "Welcome", ann[0]["subject"])
	require.Contains(t, ann[0], "image")
	oc.Fail(t, "lms.lms.api.get_announcements", map[string]any{"batch": batch}, "PermissionError")
}
