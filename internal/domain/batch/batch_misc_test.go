package batch_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

func TestBatchMisc(t *testing.T) {
	env := newEnv(t)
	instr := env.User(t, "bm-inst@example.com", "Batch Evaluator")
	student := env.User(t, "bm-stu@example.com", "LMS Student")
	outsider := env.User(t, "bm-out@example.com", "LMS Student")
	course := mkCourse(t, env, instr)
	b := mkBatch(t, env, course, instr, instr, document.Doc{"show_live_class": 1, "allow_self_enrollment": 1,
		"timetable": []any{map[string]any{"reference_doctype": "LMS Course", "reference_docname": course,
			"date": time.Now().AddDate(0, 0, 2).Format("2006-01-02"), "start_time": "09:30:00", "end_time": "10:00:00"}}})
	lc := mkLiveClass(t, env, b)
	stu := env.Login(t, student)
	stu.Call(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": b}, nil)
	inst := env.Login(t, instr)

	t.Run("timetable", func(t *testing.T) {
		env.Login(t, outsider).Fail(t, "lms.lms.doctype.lms_batch.lms_batch.get_batch_timetable", map[string]any{"batch": b}, "PermissionError")
		var rows []map[string]any
		stu.Call(t, "lms.lms.doctype.lms_batch.lms_batch.get_batch_timetable", map[string]any{"batch": b}, &rows)
		require.Len(t, rows, 2)
		require.Equal(t, "LMS Live Class", rows[0]["reference_doctype"])
		require.Equal(t, "11:00:00", rows[0]["end_time"])
		require.Equal(t, "icon-call", rows[0]["icon"])
		require.NotNil(t, rows[1]["title"])
	})

	t.Run("live class lists", func(t *testing.T) {
		var mine []map[string]any
		stu.Call(t, "lms.lms.api.get_my_live_classes", nil, &mine)
		require.Equal(t, []string{lc}, pluck(mine))
		require.Contains(t, mine[0], "course_title")
		var admin []map[string]any
		inst.Call(t, "lms.lms.api.get_admin_live_classes", nil, &admin)
		require.Equal(t, []string{lc}, pluck(admin))
	})

	t.Run("batch courses", func(t *testing.T) {
		var rows []map[string]any
		env.Guest().Call(t, "lms.lms.utils.get_batch_courses", map[string]any{"batch": b}, &rows)
		require.Len(t, rows, 1)
		require.Equal(t, course, rows[0]["name"])
		require.NotEmpty(t, rows[0]["batch_course"])
		require.Equal(t, false, rows[0]["membership"])
	})

	t.Run("chart data and student progress", func(t *testing.T) {
		stu.Fail(t, "lms.lms.utils.get_batch_chart_data", map[string]any{"batch": b}, "ValidationError")
		var chart []map[string]any
		inst.Call(t, "lms.lms.utils.get_batch_chart_data", map[string]any{"batch": b}, &chart)
		require.Len(t, chart, 1)
		require.EqualValues(t, 0, chart[0]["value"])

		stu.Fail(t, "lms.lms.utils.get_batch_student_progress", map[string]any{"batch": b, "member": student}, "ValidationError")
		var prog map[string]any
		inst.Call(t, "lms.lms.utils.get_batch_student_progress", map[string]any{"batch": b, "member": student}, &prog)
		require.Equal(t, student, prog["name"])
		require.Len(t, prog["courses"], 1)
		require.EqualValues(t, 0, prog["progress"])
	})

	t.Run("delete batch", func(t *testing.T) {
		stu.Fail(t, "lms.lms.api.delete_batch", map[string]any{"batch": b}, "PermissionError")
		inst.Call(t, "lms.lms.api.delete_batch", map[string]any{"batch": b}, nil)
		require.False(t, env.Exists("LMS Batch", b))
		var n int
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1`, b).Scan(&n))
		require.Zero(t, n)
	})
}

func TestPrograms(t *testing.T) {
	env := newEnv(t)
	author := env.User(t, "pg-a@example.com", "Course Creator")
	student := env.User(t, "pg-s@example.com", "LMS Student")
	c1, c2 := mkCourse(t, env, author), mkCourse(t, env, author)
	pub := env.InsertAs(t, author, document.Doc{"doctype": "LMS Program", "title": uniq("Pub"), "published": 1,
		"program_courses": []any{map[string]any{"course": c1}, map[string]any{"course": c2}}}).Name()
	draft := env.InsertAs(t, author, document.Doc{"doctype": "LMS Program", "title": uniq("Draft")}).Name()
	require.EqualValues(t, 2, env.Get(t, "LMS Program", pub).Int("course_count"))

	_, err := env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Program", "title": uniq("Dup"),
		"program_courses": []any{map[string]any{"course": c1}, map[string]any{"course": c1}}})
	require.ErrorContains(t, err, "has already been added to this program")

	stu := env.Login(t, student)
	var lists map[string][]map[string]any
	stu.Call(t, "lms.lms.utils.get_programs", nil, &lists)
	require.Empty(t, lists["enrolled"])
	require.Equal(t, []string{pub}, pluck(lists["published"]))

	stu.Fail(t, "lms.lms.utils.get_program_details", map[string]any{"program_name": draft}, "ValidationError")
	stu.Fail(t, "lms.lms.utils.enroll_in_program", map[string]any{"program": draft}, "ValidationError")
	env.Guest().Fail(t, "lms.lms.utils.enroll_in_program", map[string]any{"program": pub}, "AuthenticationError")

	// Before enrolling, a student can inspect a published program (e.g. from /lms/programs/:name)
	// and sees is_enrolled=false with ordered courses.
	var preview map[string]any
	stu.Call(t, "lms.lms.utils.get_program_details", map[string]any{"program_name": pub}, &preview)
	require.Equal(t, false, preview["is_enrolled"])
	require.Len(t, preview["courses"].([]any), 2)
	require.Equal(t, c1, preview["courses"].([]any)[0].(map[string]any)["name"])
	require.Equal(t, c2, preview["courses"].([]any)[1].(map[string]any)["name"])

	stu.Call(t, "lms.lms.utils.enroll_in_program", map[string]any{"program": pub}, nil)
	stu.Call(t, "lms.lms.utils.enroll_in_program", map[string]any{"program": pub}, nil)
	require.EqualValues(t, 1, env.Get(t, "LMS Program", pub).Int("member_count"))

	stu.Call(t, "lms.lms.utils.get_programs", nil, &lists)
	require.Equal(t, []string{pub}, pluck(lists["enrolled"]))
	require.Empty(t, lists["published"])

	var details map[string]any
	stu.Call(t, "lms.lms.utils.get_program_details", map[string]any{"program_name": pub}, &details)
	courses := details["courses"].([]any)
	require.Len(t, courses, 2)
	require.Equal(t, true, details["is_enrolled"])
	require.Equal(t, true, courses[0].(map[string]any)["eligible"])
	require.Equal(t, false, courses[1].(map[string]any)["eligible"])
	require.Contains(t, details, "progress")

	// Program whose title has spaces (e.g. "AI Destination") and pre-completed course syncs initial progress.
	progWithSpaces := env.InsertAs(t, author, document.Doc{"doctype": "LMS Program", "title": "AI Destination", "published": 1,
		"enforce_course_order": 1, "program_courses": []any{map[string]any{"course": c1}, map[string]any{"course": c2}}}).Name()
	require.Equal(t, "AI Destination", progWithSpaces)
	_, err = env.P.Pool.Exec(env.Ctx, `INSERT INTO lms_enrollment (name, creation, modified, modified_by, owner, course, member, member_type, progress)
		VALUES ('ENR-PRE-1', now(), now(), $1, $1, $2, $1, 'Student', 100)`, student, c1)
	require.NoError(t, err)
	stu.Call(t, "lms.lms.utils.enroll_in_program", map[string]any{"program": progWithSpaces}, nil)
	var spaceDetails map[string]any
	stu.Call(t, "lms.lms.utils.get_program_details", map[string]any{"program_name": progWithSpaces}, &spaceDetails)
	require.Equal(t, true, spaceDetails["is_enrolled"])
	require.EqualValues(t, 50, spaceDetails["progress"])
	spaceCourses := spaceDetails["courses"].([]any)
	require.Equal(t, true, spaceCourses[0].(map[string]any)["eligible"])
	require.Equal(t, true, spaceCourses[1].(map[string]any)["eligible"])
}

func TestBatchCourseClientInsertAndBatchUpdate(t *testing.T) {
	env := newEnv(t)
	eval := env.User(t, "bc-eval@example.com", "Batch Evaluator", "Course Creator")
	c1 := mkCourse(t, env, eval)
	c2 := mkCourse(t, env, eval)
	b := mkBatch(t, env, c1, eval, eval, document.Doc{})

	cl := env.Login(t, eval)
	var inserted map[string]any
	cl.Call(t, "frappe.client.insert", map[string]any{
		"doc": map[string]any{
			"doctype":     "Batch Course",
			"course":      c2,
			"evaluator":   nil,
			"parent":      b,
			"parenttype":  "LMS Batch",
			"parentfield": "courses",
		},
	}, &inserted)
	require.Equal(t, c2, inserted["course"])
	require.NotEmpty(t, inserted["title"])

	var list []map[string]any
	cl.Call(t, "frappe.client.get_list", map[string]any{
		"doctype":  "Batch Course",
		"filters":  map[string]any{"parent": b, "parenttype": "LMS Batch"},
		"fields":   []string{"name", "course", "title", "evaluator"},
		"parent":   "LMS Batch",
		"order_by": "idx",
	}, &list)
	require.Len(t, list, 2)

	// Saving batch settings without child table fields preserves newly inserted Batch Course rows.
	var updated map[string]any
	cl.Call(t, "frappe.client.set_value", map[string]any{
		"doctype": "LMS Batch",
		"name":    b,
		"fieldname": map[string]any{
			"description": "Updated batch description",
		},
	}, &updated)
	batchDoc := env.Get(t, "LMS Batch", b)
	require.Len(t, batchDoc.Children("courses"), 2)
}
