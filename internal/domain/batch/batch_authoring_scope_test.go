package batch_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/perm"
)

// Port of lms/tests/security/test_batch_authoring_scope.py.

type basFixture struct {
	instructor, evaluator, outsider, moderator, student, courseAuthor, systemManager string
	course, batch, outsiderBatch, noCreatePermBatch, liveClass                       string
}

func TestBatchAuthoringScope(t *testing.T) {
	env := newEnv(t)
	f := basFixture{
		instructor:    env.User(t, "bas-inst@example.com", "Batch Evaluator"),
		evaluator:     env.User(t, "bas-eval@example.com", "Batch Evaluator"),
		outsider:      env.User(t, "bas-out@example.com", "Batch Evaluator"),
		moderator:     env.User(t, "bas-mod@example.com", "Moderator"),
		student:       env.User(t, "bas-stu@example.com", "LMS Student"),
		courseAuthor:  env.User(t, "bas-ca@example.com", "Course Creator"),
		systemManager: env.User(t, "bas-sm@example.com", "System Manager"),
	}
	f.course = mkCourse(t, env, f.courseAuthor)
	f.batch = mkBatch(t, env, f.course, f.instructor, f.evaluator, nil)
	f.outsiderBatch = mkBatch(t, env, f.course, f.outsider, f.evaluator, nil)
	f.noCreatePermBatch = mkBatch(t, env, f.course, f.courseAuthor, f.evaluator, nil)
	f.liveClass = mkLiveClass(t, env, f.batch)
	authoring := []perm.PType{perm.Write, perm.Delete}

	t.Run("untagged evaluator cannot author a batch", func(t *testing.T) {
		for _, pt := range authoring {
			require.False(t, can(t, env, f.outsider, "LMS Batch", f.batch, pt), pt)
		}
	})

	t.Run("untagged evaluator cannot retitle through the generic api", func(t *testing.T) {
		cl := env.Login(t, f.outsider)
		cl.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Batch", "name": f.batch, "fieldname": "title", "value": "Taken over"}, "PermissionError")
		require.NotEqual(t, "Taken over", env.Get(t, "LMS Batch", f.batch).Str("title"))
	})

	t.Run("adding yourself as instructor does not authorise the save", func(t *testing.T) {
		b := env.Get(t, "LMS Batch", f.batch)
		rows := append(b.Children("instructors"), document.Doc{"instructor": f.outsider})
		_, err := env.P.Model.Update(asUser(env, f.outsider), "LMS Batch", f.batch, document.Doc{"instructors": rows})
		require.Error(t, err)
		require.Contains(t, err.Error(), "ermission")
	})

	t.Run("tagged users and moderators can author a batch", func(t *testing.T) {
		for _, u := range []string{f.instructor, f.evaluator, f.moderator} {
			for _, pt := range authoring {
				require.True(t, can(t, env, u, "LMS Batch", f.batch, pt), "%s %s", u, pt)
			}
		}
	})

	t.Run("students and guests cannot author a batch", func(t *testing.T) {
		for _, u := range []string{f.student, "Guest"} {
			require.False(t, can(t, env, u, "LMS Batch", f.batch, perm.Write), u)
		}
	})

	t.Run("untagged evaluator cannot author a live class", func(t *testing.T) {
		for _, pt := range authoring {
			require.False(t, can(t, env, f.outsider, "LMS Live Class", f.liveClass, pt), pt)
		}
	})

	t.Run("tagged users can author a live class", func(t *testing.T) {
		for _, u := range []string{f.instructor, f.evaluator, f.moderator} {
			require.True(t, can(t, env, u, "LMS Live Class", f.liveClass, perm.Write), u)
		}
	})

	t.Run("live class cannot be moved out of or into a batch you do not author", func(t *testing.T) {
		d := env.Get(t, "LMS Live Class", f.liveClass)
		d["batch_name"] = f.outsiderBatch
		require.False(t, env.P.Perm.Can(asUser(env, f.outsider), actorOf(env, f.outsider), "LMS Live Class", perm.Write, d))
		require.False(t, env.P.Perm.Can(asUser(env, f.instructor), actorOf(env, f.instructor), "LMS Live Class", perm.Write, d))
	})

	t.Run("live class can be created in a batch you author", func(t *testing.T) {
		d := document.Doc{"doctype": "LMS Live Class", "batch_name": f.batch}
		require.True(t, env.P.Perm.Can(asUser(env, f.instructor), actorOf(env, f.instructor), "LMS Live Class", perm.Create, d))
		require.False(t, env.P.Perm.Can(asUser(env, f.outsider), actorOf(env, f.outsider), "LMS Live Class", perm.Create, d))
	})

	t.Run("deleted batch does not authorise its old instructor", func(t *testing.T) {
		gone := mkBatch(t, env, f.course, f.instructor, f.evaluator, nil)
		lc := mkLiveClass(t, env, gone)
		_, err := env.P.Pool.Exec(env.Ctx, `DELETE FROM lms_batch WHERE name = $1`, gone)
		require.NoError(t, err)
		require.False(t, can(t, env, f.instructor, "LMS Live Class", lc, perm.Write))
	})

	t.Run("bare system manager keeps batch and live class access", func(t *testing.T) {
		for _, pt := range authoring {
			require.True(t, can(t, env, f.systemManager, "LMS Batch", f.batch, pt), pt)
			require.True(t, can(t, env, f.systemManager, "LMS Live Class", f.liveClass, pt), pt)
		}
	})

	t.Run("evaluator can create a batch", func(t *testing.T) {
		require.True(t, env.P.Perm.Can(asUser(env, f.outsider), actorOf(env, f.outsider), "LMS Batch", perm.Create, document.Doc{"doctype": "LMS Batch"}))
	})

	liveArgs := func(b string) map[string]any {
		return map[string]any{"batch_name": b, "title": "Hijacked Class", "duration": 30, "date": today(),
			"time": "10:00:00", "timezone": "Asia/Kolkata", "auto_recording": "No Recording",
			"zoom_account": "does-not-matter", "google_meet_account": "does-not-exist"}
	}

	t.Run("untagged evaluator cannot create zoom or meet class", func(t *testing.T) {
		cl := env.Login(t, f.outsider)
		cl.Fail(t, "lms.lms.doctype.lms_batch.lms_batch.create_live_class", liveArgs(f.batch), "PermissionError")
		cl.Fail(t, "lms.lms.doctype.lms_batch.lms_batch.create_google_meet_live_class", liveArgs(f.batch), "PermissionError")
	})

	t.Run("tagged instructor without live class create perm cannot book", func(t *testing.T) {
		require.False(t, env.P.Perm.CanDoctype(actorOf(env, f.courseAuthor), "LMS Live Class", perm.Create))
		cl := env.Login(t, f.courseAuthor)
		cl.Fail(t, "lms.lms.doctype.lms_batch.lms_batch.create_live_class", liveArgs(f.noCreatePermBatch), "PermissionError")
		cl.Fail(t, "lms.lms.doctype.lms_batch.lms_batch.create_google_meet_live_class", liveArgs(f.noCreatePermBatch), "PermissionError")
	})

	t.Run("untagged evaluator keeps read", func(t *testing.T) {
		require.NoError(t, env.P.Store.SetValue(env.Ctx, env.P.Pool, "LMS Batch", f.batch, document.Doc{"published": 0}))
		require.True(t, can(t, env, f.outsider, "LMS Batch", f.batch, perm.Read))
		require.True(t, can(t, env, f.outsider, "LMS Live Class", f.liveClass, perm.Read))
	})
}

// Port of the live-class case of lms/tests/test_permission_pairs.py.
func TestLiveClassListRead(t *testing.T) {
	env := newEnv(t)
	instr := env.User(t, "pair-instructor@example.com", "Course Creator")
	outsider := env.User(t, "pair-outsider@example.com", "LMS Student")
	course := mkCourse(t, env, instr)
	b := mkBatch(t, env, course, instr, instr, nil)
	lc := mkLiveClass(t, env, b)

	var adminRows []map[string]any
	env.Login(t, "Administrator").Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Live Class", "fields": []string{"name"}, "limit_page_length": 0}, &adminRows)
	require.Contains(t, pluck(adminRows), lc)

	var rows []map[string]any
	env.Login(t, outsider).Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Live Class", "fields": []string{"name", "start_url"}, "limit_page_length": 0}, &rows)
	require.NotContains(t, pluck(rows), lc, "an unenrolled user must see no live classes of batches they are not in")
	require.False(t, can(t, env, outsider, "LMS Live Class", lc, perm.Read))
}

func pluck(rows []map[string]any) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, document.ToString(r["name"]))
	}
	return out
}
