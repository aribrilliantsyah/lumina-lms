package lesson_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/model"
	"lms/internal/platform"
)

type event struct {
	user, name string
	data       any
}

type recorder struct {
	platform.NopPublisher
	mu     sync.Mutex
	events []event
}

func (r *recorder) PublishUser(user, ev string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event{user, ev, data})
}

func (f *fx) progressRows(lesson, member string) int64 {
	return f.count(`SELECT count(*) FROM lms_course_progress WHERE lesson = $1 AND member = $2`, lesson, member)
}

// courseWith creates a course with one chapter holding n lessons.
func (f *fx) courseWith(title, instructor string, n int) (string, string, []string) {
	c := f.course(title, instructor, 1)
	ch := f.chapter(c, title+" Chapter")
	var ls []string
	for i := 1; i <= n; i++ {
		ls = append(ls, f.lesson(ch, title+" Lesson", nil))
	}
	return c, ch, ls
}

// Port of lms/tests/security/test_progress_course_from_lesson.py.
func TestProgressCourseFromLesson(t *testing.T) {
	f := newEnv(t)
	author := f.user("pcl-author@example.com", "Course Creator", "Moderator")
	student := f.user("pcl-student@example.com", "LMS Student")
	courseA, _, lsA := f.courseWith("PCL Open", author, 1)
	courseB, _, lsB := f.courseWith("PCL Sequential", author, 3)
	f.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, courseB)
	f.enroll(student, courseA)
	sc := f.Login(t, student)
	save := func(args map[string]any) {
		sc.Call(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", args, nil)
	}
	fail := func(args map[string]any, exc string) {
		sc.Fail(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", args, exc)
	}
	locked := lsB[1]

	fail(map[string]any{"lesson": locked, "course": courseA}, "ValidationError")
	fail(map[string]any{"lesson": locked, "course": courseA, "scorm_details": map[string]any{"is_complete": true, "scorm_content": ""}}, "ValidationError")
	require.Zero(t, f.progressRows(locked, student))

	var zero any
	sc.Call(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", map[string]any{"lesson": lsB[0]}, &zero)
	require.EqualValues(t, 0, zero, "unenrolled course writes nothing")
	require.Zero(t, f.progressRows(lsB[0], student))

	f.enroll(student, courseB)
	fail(map[string]any{"lesson": locked, "course": courseA}, "ValidationError")
	fail(map[string]any{"lesson": locked}, "PermissionError")
	require.Zero(t, f.progressRows(locked, student))

	save(map[string]any{"lesson": lsA[0], "course": courseA})
	require.EqualValues(t, 1, f.progressRows(lsA[0], student))
	save(map[string]any{"lesson": lsA[0]})
	require.EqualValues(t, 1, f.progressRows(lsA[0], student))

	// Guest: the method is login-only here (inventory: auth), so nothing is written.
	r := f.Guest().Post("lms.lms.doctype.course_lesson.course_lesson.save_progress", map[string]any{"lesson": lsA[0], "course": courseA})
	require.NotEqual(t, 200, r.Status)
	require.Zero(t, f.count(`SELECT count(*) FROM lms_course_progress WHERE member = 'Guest'`))

	fail(map[string]any{"lesson": []any{"!=", ""}, "course": courseA}, "ValidationError")
	fail(map[string]any{"lesson": lsA[0], "course": []any{"!=", ""}}, "ValidationError")
	fail(map[string]any{"lesson": "no-such-lesson", "course": courseA}, "ValidationError")
}

// Port of lms/tests/security/test_course_progress_idor.py.
func TestCourseProgressIDOR(t *testing.T) {
	f := newEnv(t)
	attacker := f.user("atk@example.com", "LMS Student")
	victim := f.user("vic@example.com", "LMS Student")
	instr := f.user("pinstr@example.com", "Course Creator", "Moderator")
	course, _, ls := f.courseWith("Progress Course", instr, 1)

	dt, _ := f.P.Reg.Get("LMS Course Progress")
	for _, p := range dt.Permissions {
		if p.Role == "LMS Student" {
			require.False(t, bool(p.Create), "LMS Student must not hold create")
		}
	}

	ctx := model.Sudo(f.as(attacker))
	_, err := f.P.Model.Insert(ctx, document.Doc{"doctype": "LMS Course Progress", "member": victim, "course": course, "lesson": ls[0], "status": "Complete"})
	require.True(t, model.IsPermission(err), "%v", err)

	d, err := f.P.Model.Insert(ctx, document.Doc{"doctype": "LMS Course Progress", "course": course, "lesson": ls[0], "status": "Complete"})
	require.NoError(t, err)
	require.Equal(t, attacker, d.Str("member"))
}

// Port of lms/tests/security/test_video_watch_enrollment.py.
func TestVideoWatchEnrollment(t *testing.T) {
	f := newEnv(t)
	instr := f.user("vinstr@example.com", "Course Creator", "Moderator")
	enrolled := f.user("venr@example.com", "LMS Student")
	outsider := f.user("vout@example.com", "LMS Student")
	course, _, ls := f.courseWith("Video Course", instr, 1)
	f.enroll(enrolled, course)
	videos := []any{map[string]any{"source": "https://example.com/v.mp4", "watch_time": 999}}
	records := func(m string) int64 {
		return f.count(`SELECT count(*) FROM lms_video_watch_duration WHERE lesson = $1 AND member = $2`, ls[0], m)
	}
	f.Login(t, outsider).Fail(t, "lms.lms.api.track_video_watch_duration", map[string]any{"lesson": ls[0], "videos": videos}, "PermissionError")
	require.Zero(t, records(outsider))
	ec := f.Login(t, enrolled)
	ec.Call(t, "lms.lms.api.track_video_watch_duration", map[string]any{"lesson": ls[0], "videos": videos}, nil)
	require.EqualValues(t, 1, records(enrolled))
	require.Equal(t, "999", f.value(`SELECT watch_time FROM lms_video_watch_duration WHERE member = $1`, enrolled))
	// a shorter time never overwrites a longer one; a longer one does
	ec.Call(t, "lms.lms.api.track_video_watch_duration", map[string]any{"lesson": ls[0], "videos": []any{map[string]any{"source": "https://example.com/v.mp4", "watch_time": 5}}}, nil)
	require.Equal(t, "999", f.value(`SELECT watch_time FROM lms_video_watch_duration WHERE member = $1`, enrolled))
	ec.Call(t, "lms.lms.api.track_video_watch_duration", map[string]any{"lesson": ls[0], "videos": `[{"source": "https://example.com/v.mp4", "watch_time": 1200.5}]`}, nil)
	require.Equal(t, "1200.5", f.value(`SELECT watch_time FROM lms_video_watch_duration WHERE member = $1`, enrolled))
	require.EqualValues(t, 1, records(enrolled))

	var lesson map[string]any
	ec.Call(t, "lms.lms.utils.get_lesson", map[string]any{"course": course, "chapter": 1, "lesson": 1}, &lesson)
	require.Equal(t, []any{map[string]any{"source": "https://example.com/v.mp4", "watch_time": "1200.5"}}, lesson["videos"])
}

// Port of lms/tests/test_lesson_locking.py (lesson-area parts).
func TestLessonLocking(t *testing.T) {
	t.Run("compute locked lessons", func(t *testing.T) {
		c := func(names ...string) map[string]bool {
			m := map[string]bool{}
			for _, n := range names {
				m[n] = true
			}
			return m
		}
		require.Equal(t, c("b", "c"), access.ComputeLockedLessons([]string{"a", "b", "c"}, c()))
		require.Equal(t, c("c"), access.ComputeLockedLessons([]string{"a", "b", "c"}, c("a")))
		require.Equal(t, c(), access.ComputeLockedLessons([]string{"a", "b", "c"}, c("a", "b", "c")))
		require.Equal(t, c("d"), access.ComputeLockedLessons([]string{"a", "b", "c", "d"}, c("a", "c")))
		require.Equal(t, c(), access.ComputeLockedLessons(nil, c()))
		require.Equal(t, c("b"), access.ComputeLockedLessons([]string{"a", "b", "a"}, c()))
	})

	f := newEnv(t)
	rec := &recorder{}
	f.P.RT = rec
	student := f.user("locking-student@example.com", "LMS Student")
	author := f.user("locking-author@example.com", "Course Creator", "Moderator")
	course, _, ls := f.courseWith("Locking Course", author, 3)
	f.enroll(student, course)
	sc := f.Login(t, student)
	getOutline := func(progress bool) []map[string]any {
		var rows []map[string]any
		sc.Call(t, "lms.lms.utils.get_course_outline", map[string]any{"course": course, "progress": progress}, &rows)
		var out []map[string]any
		for _, r := range rows {
			for _, l := range r["lessons"].([]any) {
				out = append(out, l.(map[string]any))
			}
		}
		return out
	}
	getLesson := func(chapter, lesson int) map[string]any {
		var out map[string]any
		sc.Call(t, "lms.lms.utils.get_lesson", map[string]any{"course": course, "chapter": chapter, "lesson": lesson}, &out)
		return out
	}
	require.Equal(t, map[string]any{}, getLesson(9, 1), "a nonexistent lesson is empty without the gate")
	for _, l := range getOutline(true) {
		require.NotContains(t, l, "locked")
	}

	f.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, course)
	var locked []any
	for _, l := range getOutline(true) {
		locked = append(locked, l["locked"])
	}
	require.Equal(t, []any{float64(0), float64(1), float64(1)}, locked)
	for _, l := range getOutline(false) {
		require.NotContains(t, l, "locked")
	}

	p := getLesson(1, 2)
	require.EqualValues(t, 1, p["locked"])
	require.Equal(t, "1-1", p["redirect_to"])
	require.NotContains(t, p, "content")
	require.NotContains(t, p, "not_found")
	for _, cl := range [][2]int{{1, 99}, {9, 1}} {
		p = getLesson(cl[0], cl[1])
		require.EqualValues(t, 1, p["locked"])
		require.EqualValues(t, 1, p["not_found"])
		require.Equal(t, "1-1", p["redirect_to"])
	}
	p = getLesson(1, 1)
	require.Nil(t, p["locked"])
	require.Equal(t, f.value(`SELECT title FROM course_lesson WHERE name = $1`, ls[0]), p["title"])

	var ap map[string]any
	f.Login(t, author).Call(t, "lms.lms.utils.get_lesson", map[string]any{"course": course, "chapter": 1, "lesson": 3}, &ap)
	require.Nil(t, ap["locked"])

	// save_progress cannot unlock the whole course
	for _, l := range ls[1:] {
		sc.Fail(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", map[string]any{"lesson": l, "course": course}, "PermissionError")
	}
	require.Zero(t, f.progressRows(ls[2], student))

	// ...but completes the lesson the student is on, publishes to them alone and
	// recomputes the enrollment's progress and pointer.
	var progress float64
	sc.Call(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", map[string]any{"lesson": ls[0], "course": course}, &progress)
	require.InDelta(t, 33.333, progress, 0.0001)
	require.EqualValues(t, 1, f.count(`SELECT count(*) FROM lms_course_progress WHERE lesson = $1 AND member = $2 AND status = 'Complete'`, ls[0], student))
	require.Equal(t, map[string]bool{ls[2]: true}, access.LockedLessons(f.Ctx, f.P.Pool, course, student))
	require.Equal(t, "33.333", f.value(`SELECT progress::text FROM lms_enrollment WHERE member = $1 AND course = $2`, student, course))
	require.Equal(t, ls[1], f.value(`SELECT current_lesson FROM lms_enrollment WHERE member = $1 AND course = $2`, student, course))
	require.Len(t, rec.events, 1)
	require.Equal(t, student, rec.events[0].user)
	require.Equal(t, "update_lesson_progress", rec.events[0].name)
	require.Equal(t, ls[0], rec.events[0].data.(map[string]any)["lesson"])

	// redirect target follows the pointer, never a locked lesson
	p = getLesson(1, 3)
	require.EqualValues(t, 1, p["locked"])
	require.Equal(t, "1-2", p["redirect_to"])
	f.exec(`UPDATE lms_enrollment SET current_lesson = $1 WHERE member = $2`, ls[2], student)
	p = getLesson(1, 3)
	require.Equal(t, "1-2", p["redirect_to"])

	// mark_lesson_progress drives the same path
	sc.Call(t, "lms.lms.api.mark_lesson_progress", map[string]any{"course": course, "chapter_number": 1, "lesson_number": 2}, nil)
	require.EqualValues(t, 1, f.progressRows(ls[1], student))

	// a locked SCORM lesson is refused by get_lesson
	scormCh := f.chapter(course, "Locking SCORM Chapter")
	f.exec(`UPDATE course_chapter SET is_scorm_package = 1, launch_file = 'index.html' WHERE name = $1`, scormCh)
	f.lesson(scormCh, "SCORM Lesson", document.Doc{"is_scorm_package": 1})
	p = getLesson(2, 1)
	require.EqualValues(t, 1, p["locked"])
	require.NotContains(t, p, "is_scorm_package")
}

func TestLessonCompletionStats(t *testing.T) {
	f := newEnv(t)
	author := f.user("stats-author@example.com", "Course Creator")
	student := f.user("stats-student@example.com", "LMS Student")
	course, _, ls := f.courseWith("Stats Course", author, 2)
	f.enroll(student, course)
	f.Login(t, student).Call(t, "lms.lms.doctype.course_lesson.course_lesson.save_progress", map[string]any{"lesson": ls[0]}, nil)
	f.Login(t, student).Fail(t, "lms.lms.api.get_lesson_completion_stats", map[string]any{"course": course}, "ValidationError")
	var rows []map[string]any
	f.Login(t, author).Call(t, "lms.lms.api.get_lesson_completion_stats", map[string]any{"course": course}, &rows)
	require.Len(t, rows, 2)
	require.Equal(t, ls[0], rows[0]["lesson_name"])
	require.Equal(t, ls[0], rows[0]["lesson"])
	require.EqualValues(t, 1, rows[0]["completion_count"])
	require.EqualValues(t, 1, rows[0]["idx"])
	require.EqualValues(t, 1, rows[0]["chapter_idx"])
	require.Nil(t, rows[1]["lesson"])
	require.EqualValues(t, 0, rows[1]["completion_count"])
}
