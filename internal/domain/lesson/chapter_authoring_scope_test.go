package lesson_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
)

// Port of lms/tests/security/test_chapter_authoring_scope.py.
func TestChapterAuthoringScope(t *testing.T) {
	f := newEnv(t)
	mod := f.user("chs-mod@example.com", "Moderator")
	author := f.user("chs-author@example.com", "Course Creator")
	outsider := f.user("chs-outsider@example.com", "Course Creator")
	student := f.user("chs-student@example.com", "LMS Student")
	enrolled := f.user("chs-enrolled@example.com", "LMS Student")

	authorDraft := f.course("CHS Author Draft", author, 0)
	outsiderDraft := f.course("CHS Outsider Draft", outsider, 0)
	published := f.course("CHS Published", author, 1)
	authorChapter := f.chapter(authorDraft, "CHS Author Chapter")
	outsiderChapter := f.chapter(outsiderDraft, "CHS Outsider Chapter")
	publishedChapter := f.chapter(published, "CHS Published Chapter")
	authorSpare := f.Insert(t, document.Doc{"doctype": "Course Chapter", "course": authorDraft, "title": "spare"}).Name()
	f.enroll(enrolled, authorDraft)
	orphan := f.chapter(published, "CHS Orphan")
	f.exec(`UPDATE course_chapter SET course = 'chs-course-that-is-gone' WHERE name = $1`, orphan)
	courseless := f.chapter(published, "CHS Courseless")
	f.exec(`UPDATE course_chapter SET course = '' WHERE name = $1`, courseless)

	actors := map[string]string{"moderator": mod, "author": author, "outsider": outsider, "student": student, "enrolled": enrolled}
	listed := func(u string) map[string]bool {
		l, ok := f.listed(u, "Course Chapter")
		require.True(t, ok)
		return l
	}

	t.Run("author can create write and list own", func(t *testing.T) {
		created, err := f.P.Model.Insert(f.as(author), document.Doc{"doctype": "Course Chapter", "course": authorDraft, "title": "made"})
		require.NoError(t, err)
		_, err = f.P.Model.Update(f.as(author), "Course Chapter", authorChapter, document.Doc{"title": "edited by author"})
		require.NoError(t, err)
		require.Equal(t, "edited by author", f.value(`SELECT title FROM course_chapter WHERE name = $1`, authorChapter))
		l := listed(author)
		require.True(t, l[authorChapter])
		require.True(t, l[created.Name()])
	})
	t.Run("students reach published and enrolled chapters", func(t *testing.T) {
		require.True(t, f.may(student, "Course Chapter", publishedChapter, perm.Read))
		require.True(t, listed(student)[publishedChapter])
		require.True(t, f.may(enrolled, "Course Chapter", authorChapter, perm.Read))
		require.True(t, listed(enrolled)[authorChapter])
	})
	t.Run("moderator reaches every chapter", func(t *testing.T) {
		for _, ch := range []string{authorChapter, outsiderChapter, publishedChapter} {
			require.True(t, f.may(mod, "Course Chapter", ch, perm.Write))
			require.True(t, listed(mod)[ch])
		}
	})
	t.Run("outsider cannot create on another course", func(t *testing.T) {
		_, err := f.P.Model.Insert(f.as(outsider), document.Doc{"doctype": "Course Chapter", "course": authorDraft, "title": "pwn"})
		require.True(t, model.IsPermission(err), "%v", err)
	})
	t.Run("outsider cannot write, move or delete", func(t *testing.T) {
		_, err := f.P.Model.Update(f.as(outsider), "Course Chapter", authorChapter, document.Doc{"title": "PWNED"})
		require.True(t, model.IsPermission(err), "%v", err)
		_, err = f.P.Model.Update(f.as(outsider), "Course Chapter", authorChapter, document.Doc{"course": outsiderDraft})
		require.True(t, model.IsPermission(err), "%v", err)
		require.Equal(t, authorDraft, f.value(`SELECT course FROM course_chapter WHERE name = $1`, authorChapter))
		err = f.P.Model.Delete(f.as(outsider), "Course Chapter", authorSpare)
		require.True(t, model.IsPermission(err), "%v", err)
		require.True(t, f.Exists("Course Chapter", authorSpare))
	})
	t.Run("list narrowing", func(t *testing.T) {
		l := listed(outsider)
		require.False(t, l[authorChapter])
		require.True(t, l[outsiderChapter])
		l = listed(student)
		require.False(t, l[authorChapter])
		require.False(t, l[outsiderChapter])
		require.True(t, l[publishedChapter])
	})
	t.Run("authoring rule", func(t *testing.T) {
		cases := []struct {
			user, chapter string
			want          bool
		}{
			{mod, authorChapter, true}, {author, authorChapter, true}, {author, publishedChapter, true},
			{author, outsiderChapter, false}, {outsider, authorChapter, false}, {outsider, publishedChapter, false},
			{outsider, outsiderChapter, true}, {enrolled, authorChapter, false},
		}
		for _, pt := range []perm.PType{perm.Write, perm.Delete, perm.Share} {
			for _, c := range cases {
				require.Equal(t, c.want, f.may(c.user, "Course Chapter", c.chapter, pt), "%s %s %s", pt, c.user, c.chapter)
			}
		}
	})
	t.Run("read rule", func(t *testing.T) {
		cases := []struct {
			user, chapter string
			want          bool
		}{
			{mod, authorChapter, true}, {author, authorChapter, true}, {author, outsiderChapter, false},
			{outsider, authorChapter, false}, {outsider, publishedChapter, true}, {student, publishedChapter, true},
			{student, authorChapter, false}, {enrolled, authorChapter, true}, {enrolled, outsiderChapter, false},
			{"Guest", authorChapter, false},
		}
		for _, pt := range []perm.PType{perm.Read, perm.Select, perm.Print} {
			for _, c := range cases {
				require.Equal(t, c.want, f.may(c.user, "Course Chapter", c.chapter, pt), "%s %s %s", pt, c.user, c.chapter)
			}
		}
	})
	t.Run("unresolvable and empty course denied except moderator", func(t *testing.T) {
		for label, u := range actors {
			if label == "moderator" {
				continue
			}
			for _, ch := range []string{orphan, courseless} {
				require.False(t, f.may(u, "Course Chapter", ch, perm.Read), label)
				require.False(t, f.may(u, "Course Chapter", ch, perm.Write), label)
				require.False(t, listed(u)[ch], label)
			}
		}
		require.True(t, f.may(mod, "Course Chapter", orphan, perm.Read))
		require.True(t, f.may(mod, "Course Chapter", orphan, perm.Write))
		require.True(t, listed(mod)[orphan])
	})
	t.Run("no course gets mandatory error", func(t *testing.T) {
		_, err := f.P.Model.Insert(f.as(outsider), document.Doc{"doctype": "Course Chapter", "title": "no course"})
		require.True(t, compat.IsExc(err, "MandatoryError"), "%v", err)
	})
	t.Run("layers agree", func(t *testing.T) {
		for label, u := range actors {
			l := listed(u)
			for _, ch := range []string{authorChapter, outsiderChapter, publishedChapter, orphan, courseless} {
				require.Equal(t, f.may(u, "Course Chapter", ch, perm.Read), l[ch], "%s %s", label, ch)
			}
		}
	})
	t.Run("guest has no list surface", func(t *testing.T) {
		_, ok := f.listed("Guest", "Course Chapter")
		require.False(t, ok)
	})
}
