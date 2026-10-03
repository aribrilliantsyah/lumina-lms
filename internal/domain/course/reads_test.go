package course_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/course"
)

func TestCourseReads(t *testing.T) {
	f := newFx(t)
	f.allowGuests()
	instr := f.user("rd-instr@x.com", "Course Creator")
	stud := f.user("rd-stud@x.com", "LMS Student")
	mod := f.user("rd-mod@x.com", "Moderator")
	c := f.env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Read Course", "short_introduction": "x", "description": "x",
		"published": 1, "category": "Business", "featured": 1, "instructors": []any{map[string]any{"instructor": instr}}}).Name()
	other := f.course("Read Other", instr, true)
	_, err := f.env.P.Pool.Exec(context.Background(), `INSERT INTO related_courses(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, course)
		VALUES ('rc1', 'x', now(), now(), 'x', 0, 1, $1, 'LMS Course', 'related_courses', $2)`, c, other)
	require.NoError(t, err)
	_, lesson := f.chapterLesson(c, "RD")
	_, err = f.env.P.Pool.Exec(context.Background(), `INSERT INTO chapter_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, chapter)
		SELECT 'cr1', 'x', now(), now(), 'x', 0, 1, $1, 'LMS Course', 'chapters', chapter FROM course_lesson WHERE name = $2`, c, lesson)
	require.NoError(t, err)
	_, err = f.env.P.Pool.Exec(context.Background(), `INSERT INTO lesson_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, lesson)
		SELECT 'lr1', 'x', now(), now(), 'x', 0, 1, chapter, 'Course Chapter', 'lessons', name FROM course_lesson WHERE name = $1`, lesson)
	require.NoError(t, err)
	enr := f.enroll(stud, c)
	require.NoError(t, f.env.P.Store.SetValue(context.Background(), f.env.P.Pool, "LMS Enrollment", enr, document.Doc{"current_lesson": lesson, "progress": 100}))
	f.insertAs(stud, document.Doc{"doctype": "LMS Course Review", "course": c, "rating": 0.8, "review": "Nice"})

	g, sc := f.env.Guest(), f.env.Login(t, stud)

	t.Run("course details", func(t *testing.T) {
		var d map[string]any
		sc.Call(t, "lms.lms.utils.get_course_details", map[string]any{"course": c}, &d)
		require.Equal(t, c, d["name"])
		require.Equal(t, float64(1), d["rating_count"])
		require.Equal(t, "1-1", d["current_lesson"])
		require.Equal(t, enr, d["membership"].(map[string]any)["name"])
		require.Len(t, d["instructors"], 1)
		require.Equal(t, float64(0), d["quiz_count"])
		g.Call(t, "lms.lms.utils.get_course_details", map[string]any{"course": c}, &d)
		require.Equal(t, false, d["membership"])
		require.Equal(t, false, d["is_instructor"])
	})

	t.Run("categories, count, completion, reviews, related", func(t *testing.T) {
		var cats []map[string]any
		g.Call(t, "lms.lms.utils.get_course_categories", nil, &cats)
		require.Equal(t, []map[string]any{{"label": "", "value": nil}, {"label": "Business", "value": "Business"}}, cats)
		var n float64
		g.Call(t, "lms.lms.utils.get_course_count", map[string]any{"filters": map[string]any{"live": 1}}, &n)
		require.Equal(t, float64(2), n)
		var rows []map[string]any
		g.Call(t, "lms.lms.utils.get_courses", map[string]any{"filters": map[string]any{"live": 1}, "limit_page_length": 1}, &rows)
		require.Len(t, rows, 1)
		require.Equal(t, c, rows[0]["name"], "featured leads")
		g.Call(t, "lms.lms.utils.get_courses", map[string]any{"filters": map[string]any{"live": 1}, "limit_page_length": 1, "start": 1}, &rows)
		require.Equal(t, other, rows[0]["name"])
		var comp []map[string]any
		g.Call(t, "lms.lms.utils.get_course_completion_data", nil, &comp)
		require.Equal(t, []map[string]any{{"label": "Completed", "value": float64(1)}, {"label": "In Progress", "value": float64(0)}}, comp)
		var reviews []map[string]any
		g.Call(t, "lms.lms.utils.get_reviews", map[string]any{"course": c}, &reviews)
		require.Len(t, reviews, 1)
		require.InDelta(t, 4.0, reviews[0]["rating"], 0.001)
		require.Equal(t, "rd-stud", reviews[0]["owner_details"].(map[string]any)["full_name"])
		var related []map[string]any
		g.Call(t, "lms.lms.utils.get_related_courses", map[string]any{"course": c}, &related)
		require.Len(t, related, 1)
		require.Equal(t, other, related[0]["name"])
	})

	t.Run("my courses, created courses, progress distribution", func(t *testing.T) {
		var mine []map[string]any
		sc.Call(t, "lms.lms.api.get_my_courses", nil, &mine)
		require.Len(t, mine, 1)
		require.Equal(t, c, mine[0]["name"])
		var created []map[string]any
		f.env.Login(t, instr).Call(t, "lms.lms.api.get_created_courses", nil, &created)
		require.Len(t, created, 2)
		f.env.Login(t, mod).Call(t, "lms.lms.api.get_created_courses", nil, &created)
		require.Len(t, created, 2)
		var dist map[string]any
		f.env.Login(t, instr).Call(t, "lms.lms.api.get_course_progress_distribution", map[string]any{"course": c}, &dist)
		require.Equal(t, float64(100), dist["average_progress"])
		require.Equal(t, float64(1), dist["progress_distribution"].([]any)[3].(map[string]any)["value"])
		sc.Fail(t, "lms.lms.api.get_course_progress_distribution", map[string]any{"course": c}, "PermissionError")
	})

	t.Run("statistics job", func(t *testing.T) {
		require.NoError(t, course.UpdateCourseStatistics(context.Background(), f.env.P))
		require.Equal(t, int64(1), f.value("LMS Course", c, "lessons"))
		require.Equal(t, int64(1), f.value("LMS Course", c, "enrollments"))
		require.Equal(t, "4.0", f.value("LMS Course", c, "rating"))
	})

	t.Run("export round-trips through import", func(t *testing.T) {
		r := f.env.Login(t, instr).Post("lms.lms.api.export_course_as_zip", map[string]any{"course_name": c})
		require.Equal(t, 200, r.Status)
		zr, err := zip.NewReader(bytes.NewReader(r.Body), int64(len(r.Body)))
		require.NoError(t, err)
		names := map[string]bool{}
		for _, m := range zr.File {
			names[m.Name] = true
		}
		require.True(t, names["course.json"])
		require.True(t, names["instructors.json"])
		rc, _ := zr.File[0].Open()
		b, _ := io.ReadAll(rc)
		require.Contains(t, string(b), "Read Course")
		sc.Fail(t, "lms.lms.api.export_course_as_zip", map[string]any{"course_name": c}, "PermissionError")

		url := f.writeZip("roundtrip.zip", zip.Deflate, zipMembers(t, r.Body)...)
		imported, err := f.importAs(instr, url)
		require.NoError(t, err)
		require.Equal(t, "read-course-2", imported)
		require.Equal(t, int64(1), countRows(f, `SELECT count(*) FROM course_lesson WHERE course = $1`, imported))
	})

	t.Run("delete course", func(t *testing.T) {
		sc.Fail(t, "lms.lms.api.delete_course", map[string]any{"course": c}, "PermissionError")
		f.env.Login(t, instr).Call(t, "lms.lms.api.delete_course", map[string]any{"course": c}, nil)
		require.False(t, f.env.Exists("LMS Course", c))
		require.Zero(t, countRows(f, `SELECT count(*) FROM lms_enrollment WHERE course = $1`, c))
		require.Zero(t, countRows(f, `SELECT count(*) FROM course_lesson WHERE course = $1`, c))
		require.Zero(t, countRows(f, `SELECT count(*) FROM related_courses WHERE course = $1 OR parent = $1`, c))
	})
}

func zipMembers(t *testing.T, data []byte) []member {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	var out []member
	for _, m := range zr.File {
		rc, err := m.Open()
		require.NoError(t, err)
		b, _ := io.ReadAll(rc)
		out = append(out, member{m.Name, b})
	}
	return out
}

func TestCourseControllerAndNotifications(t *testing.T) {
	f := newFx(t)
	instr := f.user("ct-instr@x.com", "Course Creator")
	fan := f.user("ct-fan@x.com", "LMS Student")

	t.Run("slug naming, default instructor, publish stamps", func(t *testing.T) {
		a := f.env.Login(t, instr)
		var d1, d2 map[string]any
		a.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course", "title": "Hello World!", "short_introduction": "x", "description": "x", "published": 1}}, &d1)
		a.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course", "title": "Hello World!", "short_introduction": "x", "description": "x"}}, &d2)
		require.Equal(t, "hello-world", d1["name"])
		require.Equal(t, "hello-world-2", d2["name"])
		require.Equal(t, "Approved", d1["status"])
		require.NotEmpty(t, d1["published_on"])
		require.NotEmpty(t, d2["card_gradient"])
		require.Equal(t, instr, d1["instructors"].([]any)[0].(map[string]any)["instructor"])
		a.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Course", "title": "Paid", "short_introduction": "x", "description": "x", "paid_course": 1}}, "ValidationError")
	})

	t.Run("upcoming -> live mails interested users", func(t *testing.T) {
		c := f.env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Soon", "short_introduction": "x", "description": "x", "upcoming": 1,
			"instructors": []any{map[string]any{"instructor": instr}}}).Name()
		f.env.Insert(t, document.Doc{"doctype": "LMS Course Interest", "course": c, "user": fan})
		before := len(f.env.Mail.Sent)
		f.env.Login(t, instr).Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Course", "name": c, "fieldname": "upcoming", "value": 0}, nil)
		require.Len(t, f.env.Mail.Sent, before+1)
		require.Equal(t, "Soon is available!", f.env.Mail.Sent[before].Subject)
		require.Equal(t, int64(1), countRows(f, `SELECT count(*) FROM lms_course_interest WHERE course = $1 AND email_sent = 1`, c))
	})

	t.Run("published-course notification job", func(t *testing.T) {
		c := f.course("Fresh", instr, true)
		require.NoError(t, f.env.P.Store.SetValue(f.env.Ctx, f.env.P.Pool, "LMS Settings", "LMS Settings", document.Doc{"send_notification_for_published_courses": "In-app"}))
		require.NoError(t, course.SendNotificationForPublishedCourses(context.Background(), f.env.P))
		require.Equal(t, int64(1), f.value("LMS Course", c, "notification_sent"))
		require.Positive(t, countRows(f, `SELECT count(*) FROM notification_log WHERE document_name = $1 AND for_user = $2`, c, fan))
	})
}
