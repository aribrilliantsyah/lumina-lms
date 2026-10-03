package lesson

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
)

func TestRenameSettledUntitledLessons(t *testing.T) {
	env := apptest.New(t, domain.Area{Name: "lesson", Register: Register, Mount: Mount})
	course := env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Rename Course", "short_introduction": "x", "description": "x"}).Name()
	ch := env.Insert(t, document.Doc{"doctype": "Course Chapter", "course": course, "title": "Ch"}).Name()
	settled := env.Insert(t, document.Doc{"doctype": "Course Lesson", "chapter": ch, "title": "Untitled lesson"}).Name()
	fresh := env.Insert(t, document.Doc{"doctype": "Course Lesson", "chapter": ch, "title": "Untitled lesson"}).Name()
	still := env.Insert(t, document.Doc{"doctype": "Course Lesson", "chapter": ch, "title": "Untitled lesson"}).Name()
	_, err := env.P.Pool.Exec(env.Ctx, `UPDATE course_lesson SET title = 'Real Title', modified = now() - interval '2 days' WHERE name = $1`, settled)
	require.NoError(t, err)
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE course_lesson SET title = 'Fresh Title' WHERE name = $1`, fresh)
	require.NoError(t, err)
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE course_lesson SET modified = now() - interval '2 days' WHERE name = $1`, still)
	require.NoError(t, err)

	require.NoError(t, renameSettledUntitledLessons(env.Ctx, env.P))
	prefix := settled[:len(settled)-len(" Untitled lesson")]
	require.False(t, env.Exists("Course Lesson", settled))
	require.True(t, env.Exists("Course Lesson", prefix+" Real Title"))
	require.True(t, env.Exists("Course Lesson", fresh), "modified within a day: left alone")
	require.True(t, env.Exists("Course Lesson", still), "still untitled: left alone")
}
