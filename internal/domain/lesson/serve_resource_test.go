package lesson_test

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
)

const minPDF = "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n"

func serve(cl *apptest.Client, fileURL string) (int, string) {
	resp, body := cl.GetURL("/api/method/lms.lms.doctype.course_lesson.course_lesson.serve_resource?file_url=" + url.QueryEscape(fileURL))
	if resp == nil {
		return 0, ""
	}
	return resp.StatusCode, string(body)
}

// Port of lms/tests/security/test_serve_resource.py, plus the instructor-only
// boundary of permissions.file_has_permission.
func TestServeResource(t *testing.T) {
	f := newEnv(t)
	instr := f.user("sr-instr@example.com", "Course Creator", "Moderator")
	student := f.user("sr-stud@example.com", "LMS Student")
	outsider := f.user("sr-out@example.com", "LMS Student")
	course, _, ls := f.courseWith("Serve Course", instr, 1)
	f.enroll(student, course)

	r := f.Login(t, instr).Upload(t, "Module_1_Introduction.pdf", []byte(minPDF),
		map[string]string{"is_private": "1", "doctype": "Course Lesson", "docname": ls[0]})
	require.Equal(t, 200, r.Status, string(r.Body))
	var file map[string]any
	r.Decode(t, &file)
	fileURL := file["file_url"].(string)
	f.exec(`UPDATE file SET attached_to_doctype = 'Course Lesson', attached_to_name = $2, attached_to_field = 'content' WHERE name = $1`, file["name"], ls[0])
	content, _ := json.Marshal(map[string]any{"blocks": []any{map[string]any{"type": "upload", "data": map[string]any{"file_url": fileURL, "file_type": "PDF"}}}})
	_, err := f.P.Model.Update(f.Ctx, "Course Lesson", ls[0], document.Doc{"content": string(content)})
	require.NoError(t, err)

	st, body := serve(f.Login(t, student), fileURL)
	require.Equal(t, 200, st)
	require.Equal(t, minPDF, body)
	st, _ = serve(f.Login(t, instr), fileURL)
	require.Equal(t, 200, st)
	st, _ = serve(f.Login(t, outsider), fileURL)
	require.Equal(t, 403, st)
	st, _ = serve(f.Guest(), fileURL)
	require.Equal(t, 403, st)

	f.exec(`UPDATE course_lesson SET include_in_preview = 1 WHERE name = $1`, ls[0])
	f.setGuestAccess(true)
	st, _ = serve(f.Guest(), fileURL)
	require.Equal(t, 200, st)
	f.exec(`UPDATE course_lesson SET include_in_preview = 0 WHERE name = $1`, ls[0])

	// An unattached private file still resolves through the content search.
	f.exec(`UPDATE file SET attached_to_doctype = NULL, attached_to_name = NULL WHERE name = $1`, file["name"])
	st, _ = serve(f.Login(t, student), fileURL)
	require.Equal(t, 200, st)

	// Traversal and unknown urls are refused.
	st, _ = serve(f.Login(t, student), "/private/files/%2e%2e/x")
	require.NotEqual(t, 200, st)
	st, _ = serve(f.Login(t, student), "/private/files/nope.pdf")
	require.Equal(t, 403, st)

	// Instructor-only media: the lesson's author yes, an enrolled student no, on both
	// serve_resource and the native /private/files route (file_has_permission).
	r = f.Login(t, instr).Upload(t, "grading_notes.pdf", []byte(minPDF), map[string]string{"is_private": "1"})
	require.Equal(t, 200, r.Status)
	var notes map[string]any
	r.Decode(t, &notes)
	notesURL := notes["file_url"].(string)
	f.exec(`UPDATE file SET attached_to_doctype = 'Course Lesson', attached_to_name = $2, attached_to_field = 'instructor_content' WHERE name = $1`, notes["name"], ls[0])
	st, _ = serve(f.Login(t, student), notesURL)
	require.Equal(t, 403, st)
	st, _ = serve(f.Login(t, instr), notesURL)
	require.Equal(t, 200, st)
	resp, _ := f.Login(t, student).GetURL(notesURL)
	require.Equal(t, 403, resp.StatusCode)

	// Student media on the native route: enrolled student yes, outsider no.
	f.exec(`UPDATE file SET attached_to_doctype = 'Course Lesson', attached_to_name = $2, attached_to_field = 'content' WHERE name = $1`, file["name"], ls[0])
	resp, _ = f.Login(t, student).GetURL(fileURL)
	require.Equal(t, 200, resp.StatusCode)
	resp, _ = f.Login(t, outsider).GetURL(fileURL)
	require.Equal(t, 403, resp.StatusCode)

	// A lesson's private media is rewritten to serve_resource for everyone.
	var lesson map[string]any
	f.Login(t, student).Call(t, "lms.lms.utils.get_lesson", map[string]any{"course": course, "chapter": 1, "lesson": 1}, &lesson)
	require.Contains(t, lesson["content"], "/api/method/lms.lms.doctype.course_lesson.course_lesson.serve_resource?file_url=/private/files/")
}

// A File row naming someone else's upload does not vouch for it.
func TestServeResourceForgedReference(t *testing.T) {
	f := newEnv(t)
	victim := f.user("sr-victim@example.com", "Course Creator")
	attacker := f.user("sr-attacker@example.com", "Course Creator")
	vCourse, _, _ := f.courseWith("Victim Course", victim, 1)
	aCourse, _, aLessons := f.courseWith("Attacker Course", attacker, 1)
	_ = vCourse
	r := f.Login(t, victim).Upload(t, "secret_doc.pdf", []byte(minPDF), map[string]string{"is_private": "1"})
	require.Equal(t, 200, r.Status)
	var file map[string]any
	r.Decode(t, &file)
	fileURL := file["file_url"].(string)
	// The attacker pastes the url into their own lesson and forges an attached File row.
	_, err := f.P.Model.Update(f.Ctx, "Course Lesson", aLessons[0], document.Doc{"body": "see " + fileURL})
	require.NoError(t, err)
	f.InsertAs(t, attacker, document.Doc{"doctype": "File", "file_name": "x.pdf", "file_url": fileURL, "is_private": 1,
		"attached_to_doctype": "Course Lesson", "attached_to_name": aLessons[0], "attached_to_field": "content"})
	student := f.user("sr-accomplice@example.com", "LMS Student")
	f.enroll(student, aCourse)
	st, _ := serve(f.Login(t, student), fileURL)
	require.Equal(t, 403, st)
}
