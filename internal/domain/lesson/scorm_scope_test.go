package lesson_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
)

const (
	launchFile   = "/scorm/canary-course/canary-chapter/index.html"
	manifestFile = "/scorm/canary-course/canary-chapter/imsmanifest.xml"
	packagePath  = "/scorm/canary-course/canary-chapter"
)

var scormFields = []string{"manifest_file", "launch_file", "scorm_package", "scorm_package_path"}

// scormFixture mirrors ScormChapterFixture: an intro chapter, then a SCORM chapter.
type scormFixture struct {
	*fx
	outsider, learner, creator, moderator, manager string
	course, chapter, lesson, intro, pkg            string
}

func newScormFixture(t *testing.T) *scormFixture {
	f := newEnv(t)
	s := &scormFixture{fx: f}
	s.outsider = f.user("csf-o@example.com")
	s.learner = f.user("csf-l@example.com")
	s.creator = f.user("csf-c@example.com", "Course Creator")
	s.moderator = f.user("csf-m@example.com", "Moderator")
	s.manager = f.user("csf-a@example.com", "System Manager")
	s.course = f.course("SCORM Field Scope", s.creator, 1)
	introCh := f.chapter(s.course, "Intro Chapter")
	s.intro = f.lesson(introCh, "Intro Lesson", nil)
	s.pkg = f.Insert(t, document.Doc{"doctype": "File", "file_name": "scorm-field-scope.zip", "file_url": "/private/files/scorm-field-scope.zip", "is_private": 1, "file_size": 10}).Name()
	s.chapter = f.Insert(t, document.Doc{"doctype": "Course Chapter", "course": s.course, "title": uniq("SCORM Chapter"),
		"is_scorm_package": 1, "scorm_package": s.pkg, "scorm_package_path": packagePath, "manifest_file": manifestFile, "launch_file": launchFile}).Name()
	f.addChapterRef(s.course, s.chapter)
	s.lesson = f.lesson(s.chapter, "SCORM Lesson", nil)
	f.enroll(s.learner, s.course)
	return s
}

func (s *scormFixture) client(label string) *apptest.Client {
	switch label {
	case "guest":
		return s.Guest()
	case "outsider":
		return s.Login(s.t, s.outsider)
	case "learner":
		return s.Login(s.t, s.learner)
	case "creator":
		return s.Login(s.t, s.creator)
	case "moderator":
		return s.Login(s.t, s.moderator)
	case "manager":
		return s.Login(s.t, s.manager)
	}
	panic(label)
}

// Port of lms/tests/security/test_chapter_scorm_field_scope.py.
func TestChapterScormFieldScope(t *testing.T) {
	s := newScormFixture(t)
	stored := map[string]any{"manifest_file": manifestFile, "launch_file": launchFile, "scorm_package_path": packagePath, "scorm_package": s.pkg}
	read := func(label string) (map[string]any, map[string]any) {
		cl := s.client(label)
		var doc map[string]any
		cl.Call(t, "frappe.client.get", map[string]any{"doctype": "Course Chapter", "name": s.chapter}, &doc)
		var rows []map[string]any
		cl.Call(t, "frappe.client.get_list", map[string]any{"doctype": "Course Chapter", "filters": map[string]any{"name": s.chapter},
			"fields": append([]string{"name", "title", "course"}, scormFields...)}, &rows)
		require.Len(t, rows, 1)
		return doc, rows[0]
	}
	for _, label := range []string{"creator", "moderator", "manager"} {
		doc, row := read(label)
		for k, v := range stored {
			require.Equal(t, v, doc[k], "%s single %s", label, k)
			require.Equal(t, v, row[k], "%s list %s", label, k)
		}
	}
	doc, row := read("outsider")
	require.Equal(t, s.course, doc["course"])
	require.Equal(t, s.chapter, row["name"])
	for _, k := range scormFields {
		require.NotContains(t, doc, k)
		require.Nil(t, row[k], k)
	}
	doc, _ = read("learner")
	require.NotContains(t, doc, "launch_file")
	require.NotEmpty(t, doc["title"])
}

// Port of lms/tests/security/test_course_outline_scorm_scope.py.
func TestCourseOutlineScormScope(t *testing.T) {
	s := newScormFixture(t)
	s.setGuestAccess(true)
	lessonLess := s.Insert(t, document.Doc{"doctype": "Course Chapter", "course": s.course, "title": uniq("SCORM No Lesson"),
		"is_scorm_package": 1, "scorm_package": s.pkg, "launch_file": launchFile}).Name()
	s.addChapterRef(s.course, lessonLess)

	outline := func(label string, progress bool) map[string]map[string]any {
		var rows []map[string]any
		s.client(label).Call(t, "lms.lms.utils.get_course_outline", map[string]any{"course": s.course, "progress": progress}, &rows)
		out := map[string]map[string]any{}
		for _, r := range rows {
			out[r["name"].(string)] = r
		}
		return out
	}
	scormRows := func(label string, progress bool) []map[string]any {
		o := outline(label, progress)
		return []map[string]any{o[s.chapter], o[lessonLess]}
	}
	for _, label := range []string{"creator", "moderator"} {
		for _, r := range scormRows(label, false) {
			pkg := r["scorm_package"].(map[string]any)
			require.Equal(t, s.pkg, pkg["name"])
			require.NotEmpty(t, pkg["file_name"])
			require.NotNil(t, pkg["file_size"])
			require.NotContains(t, r, "launch_file")
		}
	}
	for _, label := range []string{"guest", "outsider", "learner", "manager"} {
		o := outline(label, false)
		row := o[s.chapter]
		require.NotNil(t, row, label)
		require.EqualValues(t, 1, row["is_scorm_package"])
		lessons := row["lessons"].([]any)
		require.Len(t, lessons, 1)
		require.Equal(t, s.lesson, lessons[0].(map[string]any)["name"])
		for _, r := range []map[string]any{row, o[lessonLess]} {
			require.Nil(t, r["scorm_package"], label)
			require.NotContains(t, r, "launch_file")
		}
		require.Empty(t, o[lessonLess]["lessons"])
	}

	s.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, s.course)
	author := outline("creator", true)[s.chapter]
	al := author["lessons"].([]any)[0].(map[string]any)
	require.NotContains(t, al, "locked")
	require.NotNil(t, author["scorm_package"])
	student := outline("learner", true)[s.chapter]
	sl := student["lessons"].([]any)[0].(map[string]any)
	require.EqualValues(t, 1, sl["locked"])
	require.Nil(t, student["scorm_package"])
}

// Port of lms/tests/security/test_scorm_playback.py.
func TestScormPlayback(t *testing.T) {
	s := newScormFixture(t)
	play := func(label string) map[string]any {
		var out map[string]any
		s.client(label).Call(t, "lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", map[string]any{"chapter": s.chapter}, &out)
		return out
	}
	require.Equal(t, launchFile, play("creator")["launch_file"])
	a := play("learner")
	require.Equal(t, launchFile, a["launch_file"])
	require.EqualValues(t, 0, a["locked"])
	require.EqualValues(t, 1, a["can_access"])
	require.Equal(t, s.lesson, a["lesson"])
	require.Equal(t, s.course, a["course"])

	a = play("outsider")
	require.Nil(t, a["launch_file"])
	require.EqualValues(t, 0, a["can_access"])
	require.EqualValues(t, 0, a["locked"])

	cl := s.client("learner")
	cl.Fail(t, "lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", map[string]any{"chapter": "no-such-chapter"}, "DoesNotExistError")
	cl.Fail(t, "lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", map[string]any{"chapter": ""}, "ValidationError")
	raw, _ := json.Marshal([]string{"!=", ""})
	r := cl.Post("lms.lms.doctype.course_chapter.course_chapter.get_scorm_playback", map[string]any{"chapter": json.RawMessage(raw)})
	require.NotEqual(t, 200, r.Status)

	s.exec(`UPDATE lms_course SET enforce_lesson_completion = 1 WHERE name = $1`, s.course)
	a = play("learner")
	require.EqualValues(t, 1, a["locked"])
	require.Nil(t, a["launch_file"])

	s.exec(`DELETE FROM lesson_reference WHERE parent = $1`, s.chapter)
	a = play("creator")
	require.Nil(t, a["lesson"])
	require.EqualValues(t, 0, a["can_access"])
}

// Port of lms/tests/security/test_lesson_instructor_content.py.
func TestLessonInstructorContent(t *testing.T) {
	f := newEnv(t)
	instr := f.user("instr@example.com", "Course Creator", "Moderator")
	student := f.user("stud@example.com", "LMS Student")
	course := f.course("Leak Course", instr, 1)
	ch := f.chapter(course, "Chapter")
	secret := `{"time":1,"blocks":[{"id":"abc123","type":"markdown","data":{"text":"INSTRUCTOR-ONLY-SECRET"}}],"version":"2.29.0"}`
	l := f.lesson(ch, "Lesson", document.Doc{"include_in_preview": 1, "instructor_content": secret, "instructor_notes": "GRADING-NOTES-be-strict"})
	f.enroll(student, course)
	get := func(cl *apptest.Client) map[string]any {
		var out map[string]any
		cl.Call(t, "lms.lms.utils.get_lesson", map[string]any{"course": course, "chapter": 1, "lesson": 1}, &out)
		return out
	}
	r := get(f.Login(t, student))
	require.Equal(t, f.value(`SELECT title FROM course_lesson WHERE name = $1`, l), r["title"])
	require.Nil(t, r["instructor_content"])
	require.Nil(t, r["instructor_notes"])

	f.setGuestAccess(true)
	r = get(f.Guest())
	require.Nil(t, r["instructor_content"])
	require.Nil(t, r["instructor_notes"])

	r = get(f.Login(t, instr))
	require.Contains(t, r["instructor_content"], "INSTRUCTOR-ONLY-SECRET")
	require.Equal(t, "GRADING-NOTES-be-strict", r["instructor_notes"])
}
