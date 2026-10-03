package batch_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

func TestBatchReadsAndEnrollment(t *testing.T) {
	env := newEnv(t)
	instr := env.User(t, "br-inst@example.com", "Batch Evaluator", "Course Creator")
	student := env.User(t, "br-stu@example.com", "LMS Student")
	other := env.User(t, "br-other@example.com", "LMS Student")
	course := mkCourse(t, env, instr)
	future := time.Now().AddDate(0, 0, 5).Format("2006-01-02")
	open := mkBatch(t, env, course, instr, instr, document.Doc{"allow_self_enrollment": 1, "seat_count": 5,
		"start_date": future, "end_date": time.Now().AddDate(0, 0, 30).Format("2006-01-02")})
	draft := mkBatch(t, env, course, instr, instr, document.Doc{"published": 0})
	closed := mkBatch(t, env, course, instr, instr, nil)

	guest := env.Guest()
	stu := env.Login(t, student)

	t.Run("slug autoname", func(t *testing.T) {
		require.Regexp(t, `^batch-\d+-\d+$`, open)
	})

	t.Run("get_batches pins published for students", func(t *testing.T) {
		var rows []map[string]any
		stu.Call(t, "lms.lms.utils.get_batches", map[string]any{"filters": map[string]any{"published": 0}}, &rows)
		names := pluck(rows)
		require.NotContains(t, names, draft)
		require.Contains(t, names, open)
		for _, r := range rows {
			require.Contains(t, r, "instructors")
		}
		var n int
		stu.Call(t, "lms.lms.utils.get_batch_count", map[string]any{"filters": map[string]any{"published": 0}}, &n)
		require.Equal(t, len(rows), n)
		var upcoming []map[string]any
		stu.Call(t, "lms.lms.utils.get_batches", map[string]any{"filters": map[string]any{"start_date": []any{">=", time.Now().Format("2006-01-02")}}}, &upcoming)
		require.Contains(t, pluck(upcoming), open)
	})

	t.Run("guest access", func(t *testing.T) {
		var rows []any
		guest.Call(t, "lms.lms.utils.get_batches", map[string]any{}, &rows)
		require.NotEmpty(t, rows)
		_, err := env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", document.Doc{"allow_guest_access": 0})
		require.NoError(t, err)
		guest.Call(t, "lms.lms.utils.get_batches", map[string]any{}, &rows)
		require.Empty(t, rows)
		var n int
		guest.Call(t, "lms.lms.utils.get_batch_count", map[string]any{}, &n)
		require.Zero(t, n)
		_, err = env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", document.Doc{"allow_guest_access": 1})
		require.NoError(t, err)
	})

	t.Run("get_batch_details hides drafts from outsiders", func(t *testing.T) {
		var d map[string]any
		stu.Call(t, "lms.lms.utils.get_batch_details", map[string]any{"batch": draft}, &d)
		require.Empty(t, d)
		stu.Call(t, "lms.lms.utils.get_batch_details", map[string]any{"batch": open}, &d)
		require.Equal(t, open, d["name"])
		require.Equal(t, true, d["accept_enrollments"])
		require.EqualValues(t, 5, d["seats_left"])
		require.NotContains(t, d, "students")
		require.Len(t, d["courses"], 1)
	})

	t.Run("enroll_in_batch", func(t *testing.T) {
		stu.Call(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": open}, nil)
		stu.Fail(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": open}, "ValidationError")
		stu.Fail(t, "lms.lms.utils.enroll_in_batch", map[string]any{"batch": closed}, "ValidationError")
		var ok bool
		require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT EXISTS(SELECT 1 FROM lms_enrollment WHERE course = $1 AND member = $2)`, course, student).Scan(&ok))
		require.True(t, ok, "batch enrollment enrols the member in the batch courses")

		var d map[string]any
		stu.Call(t, "lms.lms.utils.get_batch_details", map[string]any{"batch": open}, &d)
		require.Equal(t, []any{student}, d["students"])
		require.EqualValues(t, 4, d["seats_left"])

		var mine []map[string]any
		stu.Call(t, "lms.lms.api.get_my_batches", nil, &mine)
		require.Equal(t, []string{open}, pluck(mine))
	})

	t.Run("send_confirmation_email permission", func(t *testing.T) {
		env.Login(t, other).Fail(t, "lms.lms.doctype.lms_batch_enrollment.lms_batch_enrollment.send_confirmation_email",
			map[string]any{"doc": map[string]any{"member": student, "batch": open}}, "PermissionError")
		stu.Call(t, "lms.lms.doctype.lms_batch_enrollment.lms_batch_enrollment.send_confirmation_email",
			map[string]any{"doc": map[string]any{"member": student, "batch": open}}, nil)
	})

	t.Run("instructor sees students and created batches", func(t *testing.T) {
		cl := env.Login(t, instr)
		var d map[string]any
		cl.Call(t, "lms.lms.utils.get_batch_details", map[string]any{"batch": draft}, &d)
		require.Equal(t, draft, d["name"])
		var created []map[string]any
		cl.Call(t, "lms.lms.api.get_created_batches", nil, &created)
		require.Contains(t, pluck(created), open)
	})
}

func TestBatchValidation(t *testing.T) {
	env := newEnv(t)
	instr := env.User(t, "bv-inst@example.com", "Batch Evaluator")
	course := mkCourse(t, env, instr)
	base := document.Doc{"doctype": "LMS Batch", "title": uniq("V"), "description": "d", "batch_details": "b",
		"start_date": "2099-01-10", "end_date": "2099-01-20", "start_time": "09:00:00", "end_time": "11:00:00",
		"timezone": "UTC", "instructors": []any{map[string]any{"instructor": instr}}}
	cases := map[string]document.Doc{
		"Batch end date cannot be before":      {"end_date": "2099-01-01"},
		"Batch start time cannot be greater":   {"start_time": "12:00:00"},
		"Seat count cannot be negative":        {"seat_count": -1},
		"has already been added to this batch": {"courses": []any{map[string]any{"course": course}, map[string]any{"course": course}}},
		"Amount and currency are required":     {"paid_batch": 1},
		"Evaluation end date cannot be less":   {"evaluation_end_date": "2099-01-15"},
		"Row #1 Date cannot be outside":        {"timetable": []any{map[string]any{"date": "2099-02-01", "reference_doctype": "LMS Course", "reference_docname": course}}},
		"Row #1 Start time cannot be outside":  {"timetable": []any{map[string]any{"date": "2099-01-11", "start_time": "08:00:00", "end_time": "10:00:00", "reference_doctype": "LMS Course", "reference_docname": course}}},
		"Row #1 Start time cannot be greater":  {"timetable": []any{map[string]any{"date": "2099-01-11", "start_time": "10:00:00", "end_time": "09:30:00", "reference_doctype": "LMS Course", "reference_docname": course}}},
	}
	for msg, extra := range cases {
		d := base.Clone()
		d["title"] = uniq("V")
		for k, v := range extra {
			d[k] = v
		}
		_, err := env.P.Model.Insert(env.Ctx, d)
		require.Error(t, err, msg)
		require.Contains(t, err.Error(), msg)
	}
}
