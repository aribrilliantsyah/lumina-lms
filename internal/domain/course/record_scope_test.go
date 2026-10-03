package course_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
)

// insertAsSudo inserts as user (owner = user) bypassing permissions.
func (f *fx) insertAs(user string, d document.Doc) string {
	ctx := model.Sudo(actor.With(context.Background(), actor.Actor{User: user, Roles: []string{"All"}}))
	out, err := f.env.P.Model.Insert(ctx, d)
	require.NoError(f.t, err, "insert %s", d.Doctype())
	return out.Name()
}

func (f *fx) chapterLesson(course, title string) (string, string) {
	ch := f.env.Insert(f.t, document.Doc{"doctype": "Course Chapter", "title": title, "course": course}).Name()
	l := f.env.Insert(f.t, document.Doc{"doctype": "Course Lesson", "title": title + " L", "chapter": ch, "course": course}).Name()
	return ch, l
}

// Port of lms/tests/security/test_course_record_scope.py.
func TestCourseRecordScope(t *testing.T) {
	f := newFx(t)
	author := f.user("rsauth@x.com", "Course Creator")
	outsider := f.user("rsout@x.com", "Course Creator")
	evaluator := f.user("rseval@x.com", "Batch Evaluator")
	mod := f.user("rsmod@x.com", "Moderator")
	learner := f.user("rslrn@x.com", "LMS Student")
	other := f.user("rsoth@x.com", "LMS Student")
	enrolledCreator := f.user("rsenr@x.com", "Course Creator")
	sysman := f.user("rssys@x.com", "System Manager")

	c := f.course("Record Scope Course", author, true)
	ch, lesson := f.chapterLesson(c, "RS")
	f.enroll(learner, c)
	f.enroll(other, c)
	f.enroll(enrolledCreator, c)

	progress := f.insertAs(learner, document.Doc{"doctype": "LMS Course Progress", "lesson": lesson, "chapter": ch, "course": c, "member": learner, "status": "Complete"})
	watch := f.insertAs(learner, document.Doc{"doctype": "LMS Video Watch Duration", "lesson": lesson, "chapter": ch, "course": c, "member": learner, "source": "YouTube", "watch_time": "42"})
	review := f.insertAs(learner, document.Doc{"doctype": "LMS Course Review", "course": c, "rating": 0.8, "review": "A fine course"})
	rows := map[string]string{"LMS Course Progress": progress, "LMS Video Watch Duration": watch, "LMS Course Review": review}

	gone := "rs-course-that-is-gone"
	orphans := map[string]string{
		"LMS Course Progress":      f.insertAs(other, document.Doc{"doctype": "LMS Course Progress", "lesson": lesson, "course": c, "member": other, "status": "Complete"}),
		"LMS Video Watch Duration": f.insertAs(other, document.Doc{"doctype": "LMS Video Watch Duration", "lesson": lesson, "course": c, "member": other, "source": "Vimeo", "watch_time": "7"}),
		"LMS Course Review":        f.insertAs(other, document.Doc{"doctype": "LMS Course Review", "course": c, "rating": 0.6, "review": "Also fine"}),
	}
	for dt, name := range orphans {
		_, err := f.env.P.Pool.Exec(context.Background(), `UPDATE `+tableOf(dt)+` SET course = $2 WHERE name = $1`, name, gone)
		require.NoError(t, err)
	}
	ownProgress := f.insertAs(enrolledCreator, document.Doc{"doctype": "LMS Course Progress", "lesson": lesson, "course": c, "member": enrolledCreator, "status": "Complete"})

	readable := func(user, dt, name string) bool { return f.may(user, dt, name, perm.Read) }
	inList := func(user, dt, name string) bool {
		l, err := f.listed(user, dt)
		return err == nil && contains(l, name)
	}

	t.Run("outsider course creator reaches no record", func(t *testing.T) {
		cl := f.env.Login(t, outsider)
		for dt, name := range rows {
			cl.Fail(t, "frappe.client.get", map[string]any{"doctype": dt, "name": name}, "PermissionError")
			require.False(t, inList(outsider, dt, name), dt)
			cl.Fail(t, "frappe.client.delete", map[string]any{"doctype": dt, "name": name}, "PermissionError")
			require.True(t, f.env.Exists(dt, name))
		}
		cl.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Course Progress", "name": progress, "fieldname": "status", "value": "Incomplete"}, "PermissionError")
		require.Equal(t, "Complete", f.value("LMS Course Progress", progress, "status"))
		cl.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Video Watch Duration", "name": watch, "fieldname": "watch_time", "value": "9999"}, "PermissionError")
		require.Equal(t, "42", f.value("LMS Video Watch Duration", watch, "watch_time"))
	})

	t.Run("outsider cannot mint a completion", func(t *testing.T) {
		ctx := f.as(outsider)
		doc := document.Doc{"doctype": "LMS Course Progress", "member": other, "lesson": lesson, "status": "Complete"}
		require.False(t, f.env.P.Perm.Can(ctx, actor.From(ctx), "LMS Course Progress", perm.Create, doc))
	})

	t.Run("unrelated evaluator cannot reach a review", func(t *testing.T) {
		cl := f.env.Login(t, evaluator)
		cl.Fail(t, "frappe.client.get", map[string]any{"doctype": "LMS Course Review", "name": review}, "PermissionError")
		require.False(t, inList(evaluator, "LMS Course Review", review))
		cl.Fail(t, "frappe.client.delete", map[string]any{"doctype": "LMS Course Review", "name": review}, "PermissionError")
		require.True(t, f.env.Exists("LMS Course Review", review))
	})

	t.Run("guest reaches nothing", func(t *testing.T) {
		g := f.env.Guest()
		for dt, name := range rows {
			r := g.Post("frappe.client.get", map[string]any{"doctype": dt, "name": name})
			require.NotEqual(t, 200, r.Status)
			_, err := f.listed("Guest", dt)
			require.Error(t, err)
		}
	})

	t.Run("instructor, moderator and learner keep access", func(t *testing.T) {
		for _, u := range []string{author, mod, learner} {
			cl := f.env.Login(t, u)
			for dt, name := range rows {
				var got map[string]any
				cl.Call(t, "frappe.client.get", map[string]any{"doctype": dt, "name": name}, &got)
				require.Equal(t, name, got["name"])
				require.True(t, inList(u, dt, name), "%s %s", u, dt)
			}
		}
		f.env.Login(t, author).Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Course Progress", "name": progress, "fieldname": "status", "value": "Partially Complete"}, nil)
		require.Equal(t, "Partially Complete", f.value("LMS Course Progress", progress, "status"))
	})

	t.Run("learner writes own review", func(t *testing.T) {
		c2 := f.course("Record Scope Course B", author, true)
		f.enroll(learner, c2)
		var out map[string]any
		f.env.Login(t, learner).Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course Review", "course": c2, "rating": 1.0, "review": "Loved it"}}, &out)
		require.Equal(t, learner, out["owner"])
		f.env.Login(t, learner).Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course Review", "course": c2, "rating": 1.0, "review": "Again"}}, "ValidationError")
	})

	t.Run("member branch grants only own row", func(t *testing.T) {
		require.True(t, readable(enrolledCreator, "LMS Course Progress", ownProgress))
		require.True(t, inList(enrolledCreator, "LMS Course Progress", ownProgress))
		for dt, name := range rows {
			require.False(t, readable(enrolledCreator, dt, name), dt)
			require.False(t, inList(enrolledCreator, dt, name), dt)
		}
	})

	t.Run("record whose course is gone is denied, moderator still sees it", func(t *testing.T) {
		for _, u := range []string{outsider, evaluator, author} {
			for dt, name := range orphans {
				require.False(t, readable(u, dt, name), "%s %s", u, dt)
				require.False(t, inList(u, dt, name), "%s %s", u, dt)
			}
		}
		for dt, name := range orphans {
			require.True(t, readable(mod, dt, name))
			require.True(t, inList(mod, dt, name))
		}
	})

	t.Run("two layers agree", func(t *testing.T) {
		for _, u := range []string{outsider, evaluator, author, mod, learner, other, enrolledCreator} {
			for _, set := range []map[string]string{rows, orphans} {
				for dt, name := range set {
					l, err := f.listed(u, dt)
					if err != nil {
						continue
					}
					require.Equal(t, readable(u, dt, name), contains(l, name), "%s %s %s", u, dt, name)
				}
			}
		}
	})

	t.Run("stored row decides, not the payload", func(t *testing.T) {
		c3 := f.course("Record Scope Course C", outsider, true)
		doc, err := f.env.P.Store.Get(context.Background(), f.env.P.Pool, "LMS Course Progress", progress)
		require.NoError(t, err)
		doc["doctype"] = "LMS Course Progress"
		moved := doc.Clone()
		moved["course"] = c3
		ctx := f.as(outsider)
		require.False(t, f.env.P.Perm.Can(ctx, actor.From(ctx), "LMS Course Progress", perm.Write, moved))
		ctx = f.as(author)
		require.False(t, f.env.P.Perm.Can(ctx, actor.From(ctx), "LMS Course Progress", perm.Write, moved))
		relabelled := doc.Clone()
		relabelled["member"] = outsider
		ctx = f.as(outsider)
		require.False(t, f.env.P.Perm.Can(ctx, actor.From(ctx), "LMS Course Progress", perm.Write, relabelled))
	})

	t.Run("system manager reaches everything", func(t *testing.T) {
		for _, pt := range []perm.PType{perm.Read, perm.Write} {
			require.True(t, f.may(sysman, "LMS Course Progress", progress, pt))
			require.True(t, f.may(sysman, "LMS Course", c, pt))
		}
		require.True(t, inList(sysman, "LMS Course Progress", progress))
	})

	t.Run("learner cannot reassign own row", func(t *testing.T) {
		doc, err := f.env.P.Store.Get(context.Background(), f.env.P.Pool, "LMS Course Progress", ownProgress)
		require.NoError(t, err)
		doc["doctype"] = "LMS Course Progress"
		doc["member"] = learner
		ctx := f.as(enrolledCreator)
		require.False(t, f.env.P.Perm.Can(ctx, actor.From(ctx), "LMS Course Progress", perm.Write, doc))
	})
}

func tableOf(dt string) string {
	switch dt {
	case "LMS Course Progress":
		return "lms_course_progress"
	case "LMS Video Watch Duration":
		return "lms_video_watch_duration"
	}
	return "lms_course_review"
}
