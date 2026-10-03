package batch_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/perm"
)

// Port of lms/tests/security/test_program_authoring_scope.py.

type pasFixture struct {
	env                                   *apptest.Env
	author, colleague, moderator, student string
}

func setupPAS(t *testing.T) *pasFixture {
	env := newEnv(t)
	f := &pasFixture{env: env,
		author:    env.User(t, "pas-a@example.com", "Course Creator"),
		colleague: env.User(t, "pas-c@example.com", "Course Creator"),
		moderator: env.User(t, "pas-m@example.com", "Moderator"),
		student:   env.User(t, "pas-s@example.com"),
	}
	return f
}

// mkProgram inserts through the ordinary permission path, as the actor.
func (f *pasFixture) mkProgram(t *testing.T, owner string, published int) string {
	t.Helper()
	d, err := f.env.P.Model.Insert(asUser(f.env, owner), document.Doc{"doctype": "LMS Program", "title": uniq("Program"), "published": published})
	require.NoError(t, err)
	return d.Name()
}

func (f *pasFixture) orderFlag(t *testing.T, name string) int64 {
	return f.env.Get(t, "LMS Program", name).Int("enforce_course_order")
}

func (f *pasFixture) setOrder(user, name string, v int) error {
	_, err := f.env.P.Model.Update(asUser(f.env, user), "LMS Program", name, document.Doc{"enforce_course_order": v})
	return err
}

func (f *pasFixture) assertWriteDeleteRefused(t *testing.T, name, user string) {
	t.Helper()
	before := f.orderFlag(t, name)
	for _, pt := range []perm.PType{perm.Write, perm.Delete} {
		require.True(t, f.env.P.Perm.CanDoctype(actorOf(f.env, user), "LMS Program", pt), "no %s grant, refusal proves nothing", pt)
	}
	requirePermErr(t, f.setOrder(user, name, int(1-before)))
	requirePermErr(t, f.env.P.Model.Delete(asUser(f.env, user), "LMS Program", name))
	require.Equal(t, before, f.orderFlag(t, name), "a refused write landed anyway")
	require.True(t, f.env.Exists("LMS Program", name), "a refused delete removed the row")
}

func requirePermErr(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.Contains(t, err.Error(), "ermission")
}

func storedAuthors(t *testing.T, env *apptest.Env, program string) []string {
	var out []string
	for _, r := range env.Get(t, "LMS Program", program).Children("authors") {
		out = append(out, r.Str("author"))
	}
	return out
}

func canProgram(f *pasFixture, user, name string, pt perm.PType) bool {
	d, _ := f.env.P.Store.Get(context.Background(), f.env.P.Pool, "LMS Program", name)
	return f.env.P.Perm.Can(context.Background(), actorOf(f.env, user), "LMS Program", pt, d)
}

func TestProgramAuthoringScope(t *testing.T) {
	f := setupPAS(t)
	env := f.env

	t.Run("author writes and deletes the program they made", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		require.Equal(t, []string{f.author}, storedAuthors(t, env, prog))
		require.NoError(t, f.setOrder(f.author, prog, 1))
		require.EqualValues(t, 1, f.orderFlag(t, prog))
		disposable := f.mkProgram(t, f.author, 0)
		require.NoError(t, env.P.Model.Delete(asUser(env, f.author), "LMS Program", disposable))
		require.False(t, env.Exists("LMS Program", disposable))
	})

	t.Run("moderator writes and deletes a program they did not make", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		require.NoError(t, f.setOrder(f.moderator, prog, 1))
		require.NoError(t, env.P.Model.Delete(asUser(env, f.moderator), "LMS Program", prog))
		require.False(t, env.Exists("LMS Program", prog))
	})

	t.Run("another course creator may not write or delete", func(t *testing.T) {
		f.assertWriteDeleteRefused(t, f.mkProgram(t, f.author, 1), f.colleague)
	})

	t.Run("another course creator may not write through the api", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		env.Login(t, f.colleague).Fail(t, "frappe.client.set_value",
			map[string]any{"doctype": "LMS Program", "name": prog, "fieldname": "enforce_course_order", "value": 1}, "PermissionError")
		require.EqualValues(t, 0, f.orderFlag(t, prog))
	})

	t.Run("named co-author writes the program", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		authors := append(env.Get(t, "LMS Program", prog).Children("authors"), document.Doc{"author": f.colleague})
		_, err := env.P.Model.Update(asUser(env, f.author), "LMS Program", prog, document.Doc{"authors": authors})
		require.NoError(t, err)
		require.Contains(t, storedAuthors(t, env, prog), f.colleague)
		require.NoError(t, f.setOrder(f.colleague, prog, 1))
		require.EqualValues(t, 1, f.orderFlag(t, prog))
	})

	t.Run("program with no authors row falls back to owner", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		_, err := env.P.Pool.Exec(env.Ctx, `DELETE FROM lms_content_author WHERE parent = $1 AND parenttype = 'LMS Program'`, prog)
		require.NoError(t, err)
		require.Empty(t, storedAuthors(t, env, prog))
		require.NoError(t, f.setOrder(f.author, prog, 1))
		require.EqualValues(t, 1, f.orderFlag(t, prog))
		f.assertWriteDeleteRefused(t, prog, f.colleague)
	})

	t.Run("another course creator may not add child rows", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		course := mkCourse(t, env, f.author)
		for _, c := range []struct{ field, doctype, key, val string }{
			{"program_courses", "LMS Program Course", "course", course},
			{"program_members", "LMS Program Member", "member", f.student},
		} {
			require.True(t, env.P.Perm.CanDoctype(actorOf(env, f.colleague), "LMS Program", perm.Create))
			_, err := env.P.Model.Insert(asUser(env, f.colleague), document.Doc{"doctype": c.doctype, "parent": prog,
				"parenttype": "LMS Program", "parentfield": c.field, c.key: c.val})
			requirePermErr(t, err)
			var n int
			require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM `+tableOf(c.doctype)+` WHERE parent = $1`, prog).Scan(&n))
			require.Zero(t, n)
		}
	})

	t.Run("another course creator may not move a course row out of a program", func(t *testing.T) {
		prog := f.mkProgram(t, f.author, 1)
		course := mkCourse(t, env, f.author)
		_, err := env.P.Model.Update(asUser(env, f.author), "LMS Program", prog,
			document.Doc{"program_courses": []document.Doc{{"course": course}}})
		require.NoError(t, err)
		var row string
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT name FROM lms_program_course WHERE parent = $1`, prog).Scan(&row))

		mine := f.mkProgram(t, f.colleague, 0)
		_, err = env.P.Model.Update(asUser(env, f.colleague), "LMS Program Course", row, document.Doc{"parent": mine})
		requirePermErr(t, err)
		var parent string
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT parent FROM lms_program_course WHERE name = $1`, row).Scan(&parent))
		require.Equal(t, prog, parent, "a refused move landed anyway")

		// The parent-save entry point: the colleague submits the row under their own program.
		_, err = env.P.Model.Update(asUser(env, f.colleague), "LMS Program", mine,
			document.Doc{"program_courses": []document.Doc{{"name": row, "course": course}}})
		requirePermErr(t, err)
	})
}

func TestProgramReadIsNotNarrowed(t *testing.T) {
	f := setupPAS(t)
	env := f.env
	published := f.mkProgram(t, f.author, 1)
	unpublished := f.mkProgram(t, f.author, 0)

	t.Run("single doc read", func(t *testing.T) {
		require.True(t, canProgram(f, f.student, published, perm.Read))
		require.False(t, canProgram(f, f.student, unpublished, perm.Read))
		require.True(t, canProgram(f, f.colleague, unpublished, perm.Read))
	})

	t.Run("list read agrees with single doc read", func(t *testing.T) {
		for _, c := range []struct {
			user     string
			expected map[string]bool
		}{
			{f.colleague, map[string]bool{published: true, unpublished: true}},
			{f.student, map[string]bool{published: true, unpublished: false}},
			{f.moderator, map[string]bool{published: true, unpublished: true}},
		} {
			var rows []map[string]any
			env.Login(t, c.user).Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Program", "fields": []string{"name"}, "limit_page_length": 0}, &rows)
			listed := map[string]bool{}
			for _, n := range pluck(rows) {
				listed[n] = true
			}
			for name, visible := range c.expected {
				require.Equal(t, visible, listed[name], "%s %s list", c.user, name)
				require.Equal(t, visible, canProgram(f, c.user, name, perm.Read), "%s %s doc", c.user, name)
			}
		}
	})

	t.Run("program member reads an unpublished program", func(t *testing.T) {
		_, err := env.P.Model.Update(asUser(env, f.author), "LMS Program", unpublished,
			document.Doc{"program_members": []document.Doc{{"member": f.student}}})
		require.NoError(t, err)
		require.True(t, canProgram(f, f.student, unpublished, perm.Read))
	})
}

func TestProgramCompositionDidNotWiden(t *testing.T) {
	f := setupPAS(t)
	env := f.env
	prog := f.mkProgram(t, f.author, 1)

	t.Run("bare system manager refused write as before", func(t *testing.T) {
		mgr := env.User(t, "pas-sm@example.com", "System Manager")
		require.True(t, env.P.Perm.CanDoctype(actorOf(env, mgr), "LMS Program", perm.Write))
		require.False(t, canProgram(f, mgr, prog, perm.Write))
		require.True(t, canProgram(f, mgr, prog, perm.Read))
	})

	t.Run("student refused every authoring type", func(t *testing.T) {
		for _, pt := range []perm.PType{perm.Write, perm.Delete, perm.Create, perm.Email, perm.Share} {
			require.False(t, canProgram(f, f.student, prog, pt), pt)
		}
	})

	t.Run("role holder keeps every type the gate does not narrow", func(t *testing.T) {
		for _, pt := range []perm.PType{perm.Read, perm.Select, perm.Print, perm.Share, perm.Export, perm.Report, perm.Email} {
			require.True(t, canProgram(f, f.colleague, prog, pt), "%q", pt)
		}
	})
}

func tableOf(doctype string) string {
	return map[string]string{"LMS Program Course": "lms_program_course", "LMS Program Member": "lms_program_member"}[doctype]
}
