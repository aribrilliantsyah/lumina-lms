package course_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/perm"
)

// Port of lms/tests/security/test_course_authoring_scope.py.
func TestCourseAuthoringScope(t *testing.T) {
	f := newFx(t)
	mod := f.user("cas-mod@x.com", "Moderator")
	author := f.user("cas-author@x.com", "Course Creator")
	outsider := f.user("cas-outsider@x.com", "Course Creator")
	learner := f.user("cas-learner@x.com", "Course Creator")
	student := f.user("cas-student@x.com", "LMS Student")

	authorDraft := f.course("CAS Author Draft", author, false)
	outsiderDraft := f.course("CAS Outsider Draft", outsider, false)
	published := f.course("CAS Published", author, true)
	f.env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": learner, "course": authorDraft})

	readActors := map[string]string{"moderator": mod, "author": author, "outsider": outsider, "enrolled": learner}

	t.Run("author creates, writes and lists own course", func(t *testing.T) {
		cl := f.env.Login(t, author)
		var created map[string]any
		cl.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course", "title": "CAS Created",
			"short_introduction": "x", "description": "x", "published": 0,
			"instructors": []any{map[string]any{"instructor": author}}}}, &created)
		cl.Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Course", "name": authorDraft, "fieldname": "short_introduction", "value": "edited"}, nil)
		require.Equal(t, "edited", f.value("LMS Course", authorDraft, "short_introduction"))
		listed, err := f.listed(author, "LMS Course")
		require.NoError(t, err)
		require.Contains(t, listed, authorDraft)
		require.Contains(t, listed, created["name"])
	})

	t.Run("published listed to every role reaching the list", func(t *testing.T) {
		for label, u := range readActors {
			listed, err := f.listed(u, "LMS Course")
			require.NoError(t, err, label)
			require.Contains(t, listed, published, label)
		}
	})

	t.Run("moderator reaches every course", func(t *testing.T) {
		listed, err := f.listed(mod, "LMS Course")
		require.NoError(t, err)
		for _, c := range []string{authorDraft, outsiderDraft, published} {
			require.True(t, f.may(mod, "LMS Course", c, perm.Write))
			require.Contains(t, listed, c)
		}
	})

	t.Run("create is not narrowed", func(t *testing.T) {
		cl := f.env.Login(t, outsider)
		var created map[string]any
		cl.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course", "title": "CAS For Other",
			"short_introduction": "x", "description": "x", "published": 0,
			"instructors": []any{map[string]any{"instructor": author}}}}, &created)
		require.False(t, f.may(outsider, "LMS Course", created["name"].(string), perm.Write))
	})

	t.Run("outsider cannot write or delete another author's course", func(t *testing.T) {
		cl := f.env.Login(t, outsider)
		cl.Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Course", "name": authorDraft, "fieldname": "title", "value": "PWNED"}, "PermissionError")
		require.Equal(t, "CAS Author Draft", f.value("LMS Course", authorDraft, "title"))
		spare := f.course("CAS Author Spare", author, false)
		cl.Fail(t, "frappe.client.delete", map[string]any{"doctype": "LMS Course", "name": spare}, "PermissionError")
		require.True(t, f.env.Exists("LMS Course", spare))
	})

	t.Run("another author's draft absent from list", func(t *testing.T) {
		listed, err := f.listed(outsider, "LMS Course")
		require.NoError(t, err)
		require.NotContains(t, listed, authorDraft)
		require.Contains(t, listed, outsiderDraft)
	})

	t.Run("authoring rule", func(t *testing.T) {
		cases := []struct {
			user, course string
			want         bool
		}{
			{mod, authorDraft, true}, {author, authorDraft, true}, {author, published, true},
			{author, outsiderDraft, false}, {outsider, authorDraft, false}, {outsider, published, false},
			{outsider, outsiderDraft, true}, {learner, authorDraft, false},
		}
		for _, pt := range []perm.PType{perm.Write, perm.Delete, perm.Share} {
			for _, c := range cases {
				require.Equal(t, c.want, f.may(c.user, "LMS Course", c.course, pt), "%s %s %s", pt, c.user, c.course)
			}
		}
	})

	t.Run("read rule", func(t *testing.T) {
		cases := []struct {
			user, course string
			want         bool
		}{
			{mod, authorDraft, true}, {author, authorDraft, true}, {author, outsiderDraft, false},
			{outsider, authorDraft, false}, {outsider, published, true}, {learner, authorDraft, true},
			{learner, outsiderDraft, false}, {"Guest", authorDraft, false},
		}
		for _, pt := range []perm.PType{perm.Read, perm.Select, perm.Print} {
			for _, c := range cases {
				require.Equal(t, c.want, f.may(c.user, "LMS Course", c.course, pt), "%s %s %s", pt, c.user, c.course)
			}
		}
	})

	t.Run("two layers agree", func(t *testing.T) {
		for label, u := range readActors {
			listed, err := f.listed(u, "LMS Course")
			require.NoError(t, err)
			for _, c := range []string{authorDraft, outsiderDraft, published} {
				require.Equal(t, f.may(u, "LMS Course", c, perm.Read), contains(listed, c), "%s %s", label, c)
			}
		}
	})

	t.Run("guest and student never reach the list surface", func(t *testing.T) {
		for _, u := range []string{"Guest", student} {
			_, err := f.listed(u, "LMS Course")
			require.Error(t, err)
		}
	})
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
