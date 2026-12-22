package evaluation_test

import (
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
)

const (
	instr   = "instr@example.com"
	evaluer = "eval@example.com"
	stud    = "stud@example.com"
	other   = "other@example.com"
	modr    = "mod@example.com"
)

// certEnv: a published course with certification enabled and evaluator; stud finished it.
func certEnv(t *testing.T) (*apptest.Env, string) {
	env := newEnv(t)
	env.User(t, instr, "Course Creator")
	env.User(t, evaluer, "Batch Evaluator")
	env.User(t, stud, "LMS Student")
	env.User(t, other, "LMS Student")
	env.User(t, modr, "Moderator")
	course := env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Go 101", "description": "d", "short_introduction": "s",
		"published": 1, "enable_certification": 1, "evaluator": evaluer,
		"instructors": []any{map[string]any{"instructor": instr}}}).Name()
	env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": stud, "course": course, "progress": 100})
	env.Insert(t, document.Doc{"doctype": "LMS Enrollment", "member": other, "course": course, "progress": 40})
	return env, course
}

func TestCertificates(t *testing.T) {
	env, course := certEnv(t)
	st := env.Login(t, stud)

	var cert map[string]any
	st.Call(t, "lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", map[string]any{"course": course}, &cert)
	require.Equal(t, "Certificate", cert["template"])
	require.Equal(t, stud, cert["member"])
	name := cert["name"].(string)

	var again map[string]any
	st.Call(t, "lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", map[string]any{"course": course}, &again)
	require.Equal(t, map[string]any{"name": name, "course": course, "template": "Certificate"}, again)

	env.Login(t, other).Fail(t, "lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", map[string]any{"course": course}, "ValidationError")

	var details map[string]any
	st.Call(t, "lms.lms.api.get_certification_details", map[string]any{"course": course}, &details)
	require.Equal(t, "Go 101", details["title"])
	require.Nil(t, details["evaluator"])
	require.Equal(t, name, details["certificate"].(map[string]any)["name"])
	require.Equal(t, float64(0), details["membership"].(map[string]any)["purchased_certificate"])

	// Unpublished course: an outsider cannot read it.
	hidden := env.Insert(t, document.Doc{"doctype": "LMS Course", "title": "Hidden", "description": "d", "short_introduction": "s",
		"instructors": []any{map[string]any{"instructor": instr}}}).Name()
	st.Fail(t, "lms.lms.api.get_certification_details", map[string]any{"course": hidden}, "PermissionError")

	// Certificate list: create_certificate publishes by default; unpublishing hides it from other students but not the owner.
	var cats []map[string]any
	st.Call(t, "lms.lms.api.get_certification_categories", nil, &cats)
	require.Equal(t, []map[string]any{{"label": "Go 101", "value": "Go 101"}}, cats)
	_, err := env.P.Store.Exists(env.Ctx, env.P.Model.DB(env.Ctx), "LMS Certificate", name)
	require.NoError(t, err)
	var list []map[string]any
	st.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate", "fields": []string{"name"}, "filters": map[string]any{"member": stud}}, &list)
	require.Len(t, list, 1)
	require.Equal(t, name, list[0]["name"])
	env.Login(t, other).Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate", "fields": []string{"name"}}, &list)
	require.Len(t, list, 1)
	env.Login(t, modr).Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Certificate", "name": name, "fieldname": "published", "value": 0}, nil)
	st.Call(t, "lms.lms.api.get_certification_categories", nil, &cats)
	require.Empty(t, cats)
	env.Login(t, other).Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate", "fields": []string{"name"}}, &list)
	require.Empty(t, list)
	st.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate", "fields": []string{"name"}, "filters": map[string]any{"member": stud}}, &list)
	require.Len(t, list, 1)
	// A student may not write someone else's certificate.
	env.Login(t, other).Fail(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Certificate", "name": name, "fieldname": "published", "value": 1}, "PermissionError")
}

func TestSaveEvaluationAndCertificateDetails(t *testing.T) {
	env, course := certEnv(t)
	ev := env.Login(t, evaluer)
	args := map[string]any{"member": stud, "course": course, "date_value": "2026-10-01", "start_time": "10:00:00",
		"end_time": "11:00:00", "status": "Pass", "rating": 4, "summary": "good"}
	var name string
	ev.Call(t, "lms.lms.api.save_evaluation_details", args, &name)
	var again string
	args["rating"] = 5
	ev.Call(t, "lms.lms.api.save_evaluation_details", args, &again)
	require.Equal(t, name, again)
	require.Equal(t, 1.0, env.Get(t, "LMS Certificate Evaluation", name)["rating"])

	// Not the assigned evaluator.
	env.User(t, "eval2@example.com", "Batch Evaluator")
	e2 := env.Login(t, "eval2@example.com")
	e2.Fail(t, "lms.lms.api.save_evaluation_details", args, "PermissionError")
	env.Login(t, stud).Fail(t, "lms.lms.api.save_evaluation_details", args, "PermissionError")
	args["status"], args["rating"] = "Fail", 0
	ev.Fail(t, "lms.lms.api.save_evaluation_details", map[string]any{"member": other, "course": course, "date_value": "2026-10-01",
		"start_time": "10:00:00", "end_time": "11:00:00", "status": "Fail", "rating": 0}, "ValidationError")

	// Evaluation permissions: e2 cannot read; the member can.
	e2.Fail(t, "frappe.client.get", map[string]any{"doctype": "LMS Certificate Evaluation", "name": name}, "PermissionError")
	var list []map[string]any
	e2.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate Evaluation", "fields": []string{"name"}}, &list)
	require.Empty(t, list)
	ev.Call(t, "frappe.client.get_list", map[string]any{"doctype": "LMS Certificate Evaluation", "fields": []string{"name"}}, &list)
	require.Len(t, list, 1)
	e2.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Certificate Evaluation", "member": other,
		"course": course, "date": "2026-10-01", "start_time": "10:00:00", "status": "Pass", "rating": 1, "evaluator": "eval2@example.com"}}, "PermissionError")

	// create_lms_certificate maps the evaluation.
	var mapped map[string]any
	ev.Call(t, "lms.lms.doctype.lms_certificate_evaluation.lms_certificate_evaluation.create_lms_certificate", map[string]any{"source_name": name}, &mapped)
	require.Equal(t, "LMS Certificate", mapped["doctype"])
	require.Equal(t, stud, mapped["member"])
	require.Equal(t, course, mapped["course"])
	e2.Fail(t, "lms.lms.doctype.lms_certificate_evaluation.lms_certificate_evaluation.create_lms_certificate", map[string]any{"source_name": name}, "PermissionError")

	var cert string
	cargs := map[string]any{"member": stud, "course": course, "issue_date": "2026-10-02", "template": "Certificate"}
	ev.Call(t, "lms.lms.api.save_certificate_details", cargs, &cert)
	d := env.Get(t, "LMS Certificate", cert)
	require.Equal(t, int64(1), d["published"])
	require.Equal(t, evaluer, d["evaluator"])
	var cert2 string
	cargs["published"] = false
	ev.Call(t, "lms.lms.api.save_certificate_details", cargs, &cert2)
	require.Equal(t, cert, cert2)
	require.Equal(t, int64(0), env.Get(t, "LMS Certificate", cert)["published"])
	e2.Fail(t, "lms.lms.api.save_certificate_details", cargs, "PermissionError")
}

func TestCertificateRequests(t *testing.T) {
	env, course := certEnv(t)
	resetEvaluatorDays(t, env)
	st := env.Login(t, stud)

	var sched []map[string]any
	st.Call(t, "lms.lms.doctype.course_evaluator.course_evaluator.get_schedule", map[string]any{"course": course}, &sched)
	require.NotEmpty(t, sched)
	first := sched[0]["slots"].([]any)[0].(map[string]any)
	require.Contains(t, first, "display_start_time")
	require.Equal(t, "Asia/Jakarta", sched[0]["display_timezone"])
	require.Equal(t, "Asia/Jakarta (GMT+7:00)", sched[0]["display_timezone_label"])

	date := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	var req map[string]any
	st.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Certificate Request", "course": course,
		"member": stud, "date": date, "day": "Monday", "start_time": "09:00:00", "end_time": "10:00:00"}}, &req)
	require.Equal(t, evaluer, req["evaluator"])
	require.Equal(t, "Asia/Jakarta", req["timezone"])

	// The booked slot disappears from the schedule.
	st.Call(t, "lms.lms.doctype.course_evaluator.course_evaluator.get_schedule", map[string]any{"course": course}, &sched)
	for _, g := range sched {
		for _, s := range g["slots"].([]any) {
			m := s.(map[string]any)
			require.False(t, m["date"] == date && m["start_time"] == "09:00:00")
		}
	}

	// A second upcoming request for the same course is refused; another member cannot take the slot.
	st.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Certificate Request", "course": course,
		"date": date, "start_time": "11:00:00", "end_time": "12:00:00"}}, "ValidationError")
	ot := env.Login(t, other)
	ot.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Certificate Request", "course": course,
		"date": date, "start_time": "09:00:00", "end_time": "10:00:00"}}, "ValidationError")
	ot.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{"doctype": "LMS Certificate Request", "course": course,
		"member": stud, "date": date, "start_time": "13:00:00", "end_time": "14:00:00"}}, "PermissionError")

	var evals []map[string]any
	env.Login(t, evaluer).Call(t, "lms.lms.api.get_admin_evals", nil, &evals)
	require.Len(t, evals, 1)
	require.Equal(t, "Go 101", evals[0]["course_title"])

	// get_mapped_doc checks create on the blank target, which only a System Manager passes.
	env.Login(t, evaluer).Fail(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.create_lms_certificate_evaluation",
		map[string]any{"source_name": req["name"]}, "PermissionError")
	var mapped map[string]any
	env.Login(t, "Administrator").Call(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.create_lms_certificate_evaluation",
		map[string]any{"source_name": req["name"]}, &mapped)
	require.Equal(t, "LMS Certificate Evaluation", mapped["doctype"])
	require.Equal(t, stud, mapped["member"])
	st.Fail(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.create_lms_certificate_evaluation",
		map[string]any{"source_name": req["name"]}, "PermissionError")

	// No calendar for the evaluator: setup_calendar_event is a no-op; a stranger is refused.
	st.Call(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.setup_calendar_event", map[string]any{"eval_name": req["name"]}, nil)
	ot.Fail(t, "lms.lms.doctype.lms_certificate_request.lms_certificate_request.setup_calendar_event", map[string]any{"eval_name": req["name"]}, "PermissionError")

	ot.Fail(t, "lms.lms.api.cancel_evaluation", map[string]any{"evaluation": map[string]any{"name": req["name"], "member": other}}, "PermissionError")
	st.Call(t, "lms.lms.api.cancel_evaluation", map[string]any{"evaluation": map[string]any{"name": req["name"], "member": stud,
		"member_name": "stud", "date": date}}, nil)
	require.Equal(t, "Cancelled", env.Get(t, "LMS Certificate Request", req["name"].(string))["status"])
}

func resetEvaluatorDays(t *testing.T, env *apptest.Env) {
	var slots []any
	for _, d := range []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"} {
		slots = append(slots, map[string]any{"day": d, "start_time": "09:00:00", "end_time": "10:00:00"},
			map[string]any{"day": d, "start_time": "23:00:00", "end_time": "23:30:00"})
	}
	env.Insert(t, document.Doc{"doctype": "Course Evaluator", "evaluator": evaluer, "schedule": slots})
}

func TestDownloadPDF(t *testing.T) {
	env, course := certEnv(t)
	st := env.Login(t, stud)
	var cert map[string]any
	st.Call(t, "lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", map[string]any{"course": course}, &cert)
	args := map[string]string{"doctype": "LMS Certificate", "name": cert["name"].(string), "format": "Certificate"}
	env.Login(t, other).GetMethod("frappe.utils.print_format.download_pdf", args)
	r := env.Login(t, other).GetMethod("frappe.utils.print_format.download_pdf", args)
	require.Equal(t, 403, r.Status)
	if !hasPDFTool() {
		t.Skip("no PDF renderer on PATH")
	}
	r = st.GetMethod("frappe.utils.print_format.download_pdf", args)
	require.Equal(t, 200, r.Status, string(r.Body))
	require.Equal(t, "%PDF", string(r.Body[:4]))
}

func hasPDFTool() bool {
	for _, t := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "wkhtmltopdf"} {
		if _, err := exec.LookPath(t); err == nil {
			return true
		}
	}
	return false
}
