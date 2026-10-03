package lesson_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/access"
)

func (f *fx) refs(chapter string) []string {
	rows, err := f.P.Pool.Query(f.Ctx, `SELECT lesson FROM lesson_reference WHERE parent = $1 ORDER BY idx`, chapter)
	require.NoError(f.t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(f.t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

// Port of lms/tests/security/test_lesson_move_scope.py.
func TestLessonMoveScope(t *testing.T) {
	f := newEnv(t)
	author := f.user("mv-author@example.com", "Course Creator")
	victim := f.user("mv-victim@example.com", "Course Creator")
	student := f.user("mv-student@example.com", "LMS Student")
	own := f.course("Move Own", author, 1)
	other := f.course("Move Other", victim, 1)
	ownCh := f.chapter(own, "Own Ch")
	ownCh2 := f.chapter(own, "Own Ch2")
	otherCh := f.chapter(other, "Other Ch")
	l := f.lesson(ownCh, "Own Lesson", nil)

	move := func(user, target string) map[string]any {
		return map[string]any{"lesson": l, "sourceChapter": ownCh, "targetChapter": target, "idx": 0}
	}
	ac := f.Login(t, author)
	ac.Fail(t, "lms.lms.api.update_lesson_index", move(author, otherCh), "PermissionError")
	require.Contains(t, f.refs(ownCh), l)
	require.NotContains(t, f.refs(otherCh), l)

	ac.Fail(t, "lms.lms.api.update_lesson_index", move(author, "no-such-chapter"), "DoesNotExistError")
	require.Contains(t, f.refs(ownCh), l)

	f.Login(t, victim).Fail(t, "lms.lms.api.update_lesson_index", move(victim, ownCh2), "PermissionError")
	f.Login(t, student).Fail(t, "lms.lms.api.update_lesson_index", move(student, ownCh2), "PermissionError")
	r := f.Guest().Post("lms.lms.api.update_lesson_index", move("Guest", ownCh2))
	require.NotEqual(t, 200, r.Status)

	ac.Call(t, "lms.lms.api.update_lesson_index", move(author, ownCh2), nil)
	require.NotContains(t, f.refs(ownCh), l)
	require.Equal(t, []string{l}, f.refs(ownCh2))
	require.Equal(t, ownCh2, f.value(`SELECT chapter FROM course_lesson WHERE name = $1`, l))

	upsert := func(name, course, title string) map[string]any {
		return map[string]any{"title": title, "course": course, "is_scorm_package": false, "name": name}
	}
	ac.Fail(t, "lms.lms.api.upsert_chapter", upsert(otherCh, own, "Retitled"), "PermissionError")
	require.Equal(t, other, f.value(`SELECT course FROM course_chapter WHERE name = $1`, otherCh))
	require.NotEqual(t, "Retitled", f.value(`SELECT title FROM course_chapter WHERE name = $1`, otherCh))

	ac.Call(t, "lms.lms.api.upsert_chapter", upsert(ownCh, own, "Own Retitled"), nil)
	require.Equal(t, "Own Retitled", f.value(`SELECT title FROM course_chapter WHERE name = $1`, ownCh))
}

// Port of lms/tests/security/test_lesson_course_resolution.py.
func TestLessonCourseResolution(t *testing.T) {
	f := newEnv(t)
	a := f.user("rlc-a@example.com", "Course Creator")
	b := f.user("rlc-b@example.com", "Course Creator")
	departed := f.course("Resolve Source", a, 1)
	arrived := f.course("Resolve Target", b, 1)
	ch := f.chapter(departed, "Resolve Chapter")
	l := f.lesson(ch, "Resolve Lesson", nil)
	mirror := func() string { return f.value(`SELECT course FROM course_lesson WHERE name = $1`, l) }
	resolve := func(name string) string { return access.ResolveLessonCourse(f.Ctx, f.P.Pool, name) }

	require.Equal(t, departed, resolve(l))
	require.Equal(t, departed, mirror())

	_, err := f.P.Model.Update(f.Ctx, "Course Chapter", ch, document.Doc{"course": arrived})
	require.NoError(t, err)
	require.Equal(t, arrived, resolve(l))
	require.Equal(t, departed, mirror(), "the fetch_from mirror still names the course the lesson left")

	_, err = f.P.Model.Update(f.Ctx, "Course Lesson", l, document.Doc{"title": uniq("Touched")})
	require.NoError(t, err)
	require.Equal(t, arrived, mirror())

	f.exec(`UPDATE course_chapter SET course = 'no-such-course' WHERE name = $1`, ch)
	require.Equal(t, "no-such-course", resolve(l))
	f.exec(`UPDATE course_lesson SET chapter = NULL WHERE name = $1`, l)
	require.Equal(t, "", resolve(l))
	require.Equal(t, "", resolve("no-such-lesson"))
	require.Equal(t, "", resolve(""))
}

func TestLessonStructureMethods(t *testing.T) {
	f := newEnv(t)
	author := f.user("struct-author@example.com", "Course Creator")
	outsider := f.user("struct-out@example.com", "Course Creator")
	student := f.user("struct-student@example.com", "LMS Student")
	course := f.course("Structure", author, 1)
	ch1 := f.chapter(course, "Ch1")
	ch2 := f.chapter(course, "Ch2")
	ch3 := f.chapter(course, "Ch3")
	ac := f.Login(t, author)

	// create_lesson
	var name string
	ac.Call(t, "lms.lms.api.create_lesson", map[string]any{"chapter": ch1}, &name)
	require.Contains(t, name, "Untitled lesson")
	require.Equal(t, []string{name}, f.refs(ch1))
	require.Equal(t, course, f.value(`SELECT course FROM course_lesson WHERE name = $1`, name))
	f.Login(t, outsider).Fail(t, "lms.lms.api.create_lesson", map[string]any{"chapter": ch1}, "PermissionError")
	ac.Fail(t, "lms.lms.api.create_lesson", map[string]any{"chapter": "nope"}, "ValidationError")

	l2 := f.lesson(ch1, "Second", nil)
	l3 := f.lesson(ch1, "Third", nil)
	ac.Call(t, "lms.lms.api.update_lesson_index", map[string]any{"lesson": l3, "sourceChapter": ch1, "targetChapter": ch1, "idx": 0}, nil)
	require.Equal(t, []string{l3, name, l2}, f.refs(ch1))

	// update_chapter_index
	ac.Call(t, "lms.lms.api.update_chapter_index", map[string]any{"chapter": ch3, "course": course, "idx": 0}, nil)
	require.Equal(t, "1", f.value(`SELECT idx::text FROM chapter_reference WHERE chapter = $1`, ch3))
	require.Equal(t, "2", f.value(`SELECT idx::text FROM chapter_reference WHERE chapter = $1`, ch1))
	f.Login(t, student).Fail(t, "lms.lms.api.update_chapter_index", map[string]any{"chapter": ch3, "course": course, "idx": 1}, "PermissionError")

	// delete_lesson: references reindexed, progress removed, notes deleted, lesson gone
	f.Insert(t, document.Doc{"doctype": "LMS Lesson Note", "lesson": name, "member": student, "note": "n", "color": "Red"})
	f.exec(`INSERT INTO lms_course_progress(name, owner, creation, modified, modified_by, docstatus, idx, lesson, member, course, status)
		VALUES ('p1', 'Administrator', now(), now(), 'Administrator', 0, 0, $1, $2, $3, 'Complete')`, name, student, course)
	f.Login(t, outsider).Fail(t, "lms.lms.api.delete_lesson", map[string]any{"lesson": name, "chapter": ch1}, "PermissionError")
	// Course Creator holds no delete docperm on Course Lesson, so frappe.delete_doc
	// refuses an instructor too and the whole request rolls back.
	ac.Fail(t, "lms.lms.api.delete_lesson", map[string]any{"lesson": name, "chapter": ch1}, "PermissionError")
	require.Equal(t, []string{l3, name, l2}, f.refs(ch1))
	mod := f.Login(t, f.user("struct-mod@example.com", "Moderator"))
	mod.Call(t, "lms.lms.api.delete_lesson", map[string]any{"lesson": name, "chapter": ch1}, nil)
	require.False(t, f.Exists("Course Lesson", name))
	require.Equal(t, []string{l3, l2}, f.refs(ch1))
	require.Equal(t, int64(0), f.count(`SELECT count(*) FROM lms_course_progress WHERE lesson = $1`, name))
	require.Equal(t, int64(0), f.count(`SELECT count(*) FROM lms_lesson_note WHERE lesson = $1`, name))

	// delete_chapter: chapter, lessons, refs gone, remaining chapters reindexed
	ac.Fail(t, "lms.lms.api.delete_chapter", map[string]any{"chapter": []any{"not", "a", "name"}}, "ValidationError")
	ac.Call(t, "lms.lms.api.delete_chapter", map[string]any{"chapter": ch1}, nil)
	require.False(t, f.Exists("Course Chapter", ch1))
	require.False(t, f.Exists("Course Lesson", l2))
	require.Equal(t, int64(0), f.count(`SELECT count(*) FROM lesson_reference WHERE parent = $1`, ch1))
	require.Equal(t, "1", f.value(`SELECT idx::text FROM chapter_reference WHERE chapter = $1`, ch3))
	require.Equal(t, "2", f.value(`SELECT idx::text FROM chapter_reference WHERE chapter = $1`, ch2))

	// upsert_chapter creates a chapter and links it into the outline
	var created map[string]any
	ac.Call(t, "lms.lms.api.upsert_chapter", map[string]any{"title": "New Chapter", "course": course, "is_scorm_package": false}, &created)
	require.Equal(t, "New Chapter", created["title"])
	require.Equal(t, "3", f.value(`SELECT idx::text FROM chapter_reference WHERE chapter = $1`, created["name"]))
	r := ac.GetMethod("lms.lms.api.upsert_chapter", map[string]string{"title": "x", "course": course, "is_scorm_package": "0"})
	require.NotEqual(t, 200, r.Status, "upsert_chapter is POST only")
}
