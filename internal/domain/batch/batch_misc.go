package batch

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/store"
)

func registerBatchMisc(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.delete_batch", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, deleteBatch(common.Ctx(c), p, a.String("batch"))
	})
	p.Methods.Add("lms.lms.api.get_my_live_classes", func(c *echo.Context, a compat.Args) (any, error) {
		return getMyLiveClasses(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.get_admin_live_classes", func(c *echo.Context, a compat.Args) (any, error) {
		return getAdminLiveClasses(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.doctype.lms_batch.lms_batch.get_batch_timetable", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatchTimetable(common.Ctx(c), p, a.String("batch"))
	})
	p.Methods.AddGuest("lms.lms.utils.get_batch_courses", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatchCourses(common.Ctx(c), p, a.String("batch"))
	})
	p.Methods.Add("lms.lms.utils.get_batch_chart_data", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatchChartData(common.Ctx(c), p, a.String("batch"))
	})
	p.Methods.Add("lms.lms.utils.get_batch_student_progress", func(c *echo.Context, a compat.Args) (any, error) {
		return getBatchStudentProgress(common.Ctx(c), p, a.String("member"), a.String("batch"))
	})
}

// deleteBatch ports api.delete_batch (raw deletes, like frappe.db.delete).
func deleteBatch(ctx context.Context, p *platform.Platform, batch string) error {
	if !access.CanModifyBatch(ctx, p.Model.DB(ctx), batch, actor.From(ctx).User) {
		return compat.Permission("You do not have permission to delete this batch.")
	}
	return p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		q := p.Model.DB(ctx)
		stmts := []string{
			`DELETE FROM lms_batch_enrollment WHERE batch = $1`,
			`DELETE FROM batch_course WHERE parent = $1 AND parenttype = 'LMS Batch'`,
			`DELETE FROM lms_assessment WHERE parent = $1 AND parenttype = 'LMS Batch'`,
			`DELETE FROM lms_batch_timetable WHERE parent = $1 AND parenttype = 'LMS Batch'`,
			`DELETE FROM lms_batch_feedback WHERE batch = $1`,
		}
		if _, err := p.Store.Meta("Discussion Topic"); err == nil {
			stmts = append(stmts,
				`DELETE FROM discussion_reply WHERE topic IN (SELECT name FROM discussion_topic WHERE reference_doctype = 'LMS Batch' AND reference_docname = $1)`,
				`DELETE FROM discussion_topic WHERE reference_doctype = 'LMS Batch' AND reference_docname = $1`)
		}
		stmts = append(stmts, `DELETE FROM lms_batch WHERE name = $1`)
		for _, s := range stmts {
			if _, err := q.Exec(ctx, s, batch); err != nil {
				return err
			}
		}
		return nil
	})
}

var liveClassListFields = []string{"name", "title", "description", "time", "date", "duration", "attendees", "start_url", "join_url", "owner"}

// getMyLiveClasses ports api.get_my_live_classes.
func getMyLiveClasses(ctx context.Context, p *platform.Platform) (any, error) {
	q := p.Model.DB(ctx)
	batches, err := p.Store.Pluck(ctx, q, "LMS Batch Enrollment", "batch", store.Eq(map[string]any{"member": actor.From(ctx).User}))
	if err != nil {
		return nil, err
	}
	vals := make([]any, len(batches))
	for i, b := range batches {
		vals[i] = b
	}
	today, _ := nowClock(ctx, p)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Live Class", Fields: liveClassListFields,
		Filters: []store.Filter{{Field: "date", Op: ">=", Value: today}, {Field: "batch_name", Op: "in", Value: vals}},
		OrderBy: "date", Limit: 2})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		// Python reads live_class.course, which the row never carries.
		r["course_title"] = nil
	}
	return rows, nil
}

// getAdminLiveClasses ports api.get_admin_live_classes.
func getAdminLiveClasses(ctx context.Context, p *platform.Platform) (any, error) {
	today, _ := nowClock(ctx, p)
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT lc.name FROM course_instructor ci JOIN lms_live_class lc ON ci.parent = lc.batch_name
		WHERE ci.instructor = $1 AND lc.date >= $2::date ORDER BY lc.date ASC LIMIT 4`, actor.From(ctx).User, today)
	if err != nil {
		return nil, err
	}
	var names []any
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			names = append(names, n)
		}
	}
	rows.Close()
	out := []document.Doc{}
	for _, n := range names {
		r, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Live Class", Fields: liveClassListFields,
			Filters: store.Eq(map[string]any{"name": n}), Limit: 1})
		if err != nil {
			return nil, err
		}
		out = append(out, r...)
	}
	return out, nil
}

// getBatchTimetable ports lms_batch.get_batch_timetable.
func getBatchTimetable(ctx context.Context, p *platform.Platform, batch string) (any, error) {
	a := actor.From(ctx)
	q := p.Model.DB(ctx)
	if !exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, a.User) &&
		!a.HasAnyRole(roleModerator, roleEvaluator) {
		return nil, compat.Permission("You do not have permission to access announcements for this batch.")
	}
	timetable, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Batch Timetable",
		Fields:  []string{"reference_doctype", "reference_docname", "date", "start_time", "end_time", "milestone", "name", "idx", "parent"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "date"})
	if err != nil {
		return nil, err
	}
	show, _ := p.Store.Value(ctx, q, "LMS Batch", batch, "show_live_class")
	if compat.Truthy(show) {
		classes, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Live Class",
			Fields: []string{"name", "title", "date", "time", "duration", "join_url"}, Filters: store.Eq(map[string]any{"batch_name": batch}), OrderBy: "date"})
		if err != nil {
			return nil, err
		}
		for _, c := range classes {
			start, _ := timeOf(c["time"])
			timetable = append(timetable, document.Doc{"name": c.Name(), "title": c["title"], "date": c["date"],
				"start_time": c["time"], "duration": c["duration"], "url": c["join_url"],
				"end_time":          compat.Time(start + time.Duration(c.Int("duration"))*time.Minute),
				"reference_doctype": "LMS Live Class", "reference_docname": c.Name(), "icon": "icon-call"})
		}
	}
	for _, e := range timetable {
		if err := timetableDetails(ctx, p, e, a.User); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(timetable, func(i, j int) bool { return dateStr(timetable[i]["date"]) < dateStr(timetable[j]["date"]) })
	return timetable, nil
}

func timetableDetails(ctx context.Context, p *platform.Platform, e document.Doc, user string) error {
	q := p.Model.DB(ctx)
	dt, name := e.Str("reference_doctype"), e.Str("reference_docname")
	if _, err := p.Store.Meta(dt); err == nil && name != "" {
		e["title"], _ = p.Store.Value(ctx, q, dt, name, "title")
	} else {
		e["title"] = nil
	}
	switch dt {
	case "Course Lesson":
		course, _ := p.Store.Value(ctx, q, "Course Lesson", name, "course")
		e["url"] = common.LMSRoute(p, "courses/"+document.ToString(course)+"/learn/"+lessonIndex(ctx, p, name))
		e["completed"] = exists(ctx, p, `SELECT 1 FROM lms_course_progress WHERE lesson = $1 AND member = $2 AND status = 'Complete'`, name, user)
	case "LMS Quiz":
		e["url"] = "/quizzes"
		quizDetails(ctx, p, e, name, user)
	case "LMS Assignment":
		assignmentDetails(ctx, p, e, name, user)
	}
	return nil
}

// quizDetails ports utils.get_quiz_details (merged into the entry).
func quizDetails(ctx context.Context, p *platform.Platform, e document.Doc, quiz, user string) {
	q := p.Model.DB(ctx)
	e["assessment_name"] = quiz
	e["title"], _ = p.Store.Value(ctx, q, "LMS Quiz", quiz, "title")
	subs, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Quiz Submission", Fields: []string{"name", "score", "percentage"},
		Filters: store.Eq(map[string]any{"member": user, "quiz": quiz}), OrderBy: "percentage desc"})
	if len(subs) > 0 {
		e["submission"] = subs[0]
		e["completed"] = true
		if subs[0].Float("percentage") != 0 {
			e["status"] = subs[0]["percentage"]
		} else {
			e["status"] = subs[0]["score"]
		}
		e["url"] = "/quiz-submission/" + subs[0].Name()
	} else {
		e["status"], e["color"], e["completed"] = "Not Attempted", "red", false
		e["url"] = "/quiz/" + quiz
	}
	e["edit_url"] = "/quizzes/edit/" + quiz
}

// assignmentDetails ports utils.get_assignment_details (merged into the entry).
func assignmentDetails(ctx context.Context, p *platform.Platform, e document.Doc, assignment, user string) {
	q := p.Model.DB(ctx)
	e["assessment_name"] = assignment
	e["title"], _ = p.Store.Value(ctx, q, "LMS Assignment", assignment, "title")
	subs, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Assignment Submission", Fields: []string{"name", "status", "comments"},
		Filters: store.Eq(map[string]any{"member": user, "assignment": assignment}), Limit: 1})
	e["completed"] = false
	submission := "new"
	if len(subs) > 0 {
		e["submission"], e["completed"], e["status"] = subs[0], true, subs[0]["status"]
		submission = subs[0].Name()
	} else {
		e["status"], e["color"] = "Not Attempted", "red"
	}
	e["edit_url"] = "/assignments/edit/" + assignment
	e["url"] = common.LMSRoute(p, "assignment-submission/"+assignment+"/"+submission)
}

// getBatchCourses ports utils.get_batch_courses.
func getBatchCourses(ctx context.Context, p *platform.Platform, batch string) (any, error) {
	out := []document.Doc{}
	if !guestAllowed(ctx, p) {
		return out, nil
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Batch Course", Fields: []string{"name", "course"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "idx"})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		d, err := courseDetails(ctx, p, r.Str("course"))
		if err != nil {
			return nil, err
		}
		if d.Str("name") != "" {
			d["batch_course"] = r.Name()
			out = append(out, d)
		}
	}
	return out, nil
}

// getBatchChartData ports utils.get_batch_chart_data.
func getBatchChartData(ctx context.Context, p *platform.Platform, batch string) (any, error) {
	q := p.Model.DB(ctx)
	if !access.CanModifyBatch(ctx, q, batch, actor.From(ctx).User) {
		return nil, compat.Validation("You are not authorized to view the chart data of this batch.")
	}
	if ok, _ := p.Store.Exists(ctx, q, "LMS Batch", batch); !ok {
		return nil, compat.Validation("The specified batch does not exist.")
	}
	queries := []string{
		`SELECT bc.title, count(DISTINCT CASE WHEN e.progress = 100 THEN e.member END)
		 FROM batch_course bc LEFT JOIN lms_batch_enrollment be ON be.batch = bc.parent
		 LEFT JOIN lms_enrollment e ON e.course = bc.course AND e.member = be.member
		 WHERE bc.parent = $1 GROUP BY bc.course, bc.title`,
		`SELECT a.title, count(DISTINCT CASE WHEN s.status = 'Pass' THEN s.member END)
		 FROM lms_assessment la JOIN lms_assignment a ON a.name = la.assessment_name
		 LEFT JOIN lms_batch_enrollment be ON be.batch = la.parent
		 LEFT JOIN lms_assignment_submission s ON s.assignment = la.assessment_name AND s.member = be.member
		 WHERE la.parent = $1 AND la.assessment_type = 'LMS Assignment' GROUP BY la.assessment_name, a.title`,
		`SELECT qz.title, count(DISTINCT CASE WHEN s.percentage >= s.passing_percentage THEN s.member END)
		 FROM lms_assessment la JOIN lms_quiz qz ON qz.name = la.assessment_name
		 LEFT JOIN lms_batch_enrollment be ON be.batch = la.parent
		 LEFT JOIN lms_quiz_submission s ON s.quiz = la.assessment_name AND s.member = be.member
		 WHERE la.parent = $1 AND la.assessment_type = 'LMS Quiz' GROUP BY la.assessment_name, qz.title`,
	}
	out := []map[string]any{}
	for _, sql := range queries {
		rows, err := q.Query(ctx, sql, batch)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var title *string
			var n int64
			if err := rows.Scan(&title, &n); err != nil {
				rows.Close()
				return nil, err
			}
			var t any
			if title != nil {
				t = *title
			}
			out = append(out, map[string]any{"task": t, "value": n})
		}
		rows.Close()
	}
	return out, nil
}

func flt2(v float64) float64 { return math.Round(v*100) / 100 }

// getBatchStudentProgress ports utils.get_batch_student_progress.
func getBatchStudentProgress(ctx context.Context, p *platform.Platform, member, batch string) (any, error) {
	q := p.Model.DB(ctx)
	if !access.CanModifyBatch(ctx, q, batch, actor.From(ctx).User) {
		return nil, compat.Validation("You are not authorized to view the students of this batch.")
	}
	udt, err := p.Store.Meta("User")
	if err != nil {
		return nil, err
	}
	fields := []string{"full_name", "email", "username", "user_image", "name"}
	if udt.HasColumn("last_active") {
		fields = append(fields, "last_active")
	}
	users, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: fields, Filters: store.Eq(map[string]any{"name": member}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, compat.NotFound("User %s not found", member)
	}
	d := users[0]
	d["last_active"] = nil
	if t, ok := toTime(users[0]["last_active"]); ok && fieldsHas(fields, "last_active") {
		d["last_active"] = t.Format("02 Jan 06")
	}

	courses, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Batch Course", Fields: []string{"course", "title"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "idx"})
	if err != nil {
		return nil, err
	}
	var courseRows []map[string]any
	total := 0.0
	for _, c := range courses {
		var prog *float64
		_ = q.QueryRow(ctx, `SELECT progress FROM lms_enrollment WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, c.Str("course"), d.Str("email")).Scan(&prog)
		var pv any = int64(0)
		if prog != nil && *prog != 0 {
			pv = *prog
			total += *prog
		}
		courseRows = append(courseRows, map[string]any{"course": c["course"], "title": c["title"], "progress": pv})
	}
	if courseRows == nil {
		courseRows = []map[string]any{}
	}
	d["courses"] = courseRows
	avgCourse := 0.0
	if len(courses) > 0 {
		avgCourse = flt2(total / float64(len(courses)))
	}
	d["average_course_progress"] = numOrZero(avgCourse, len(courses) > 0)

	assessments, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Assessment", Fields: []string{"name", "assessment_type", "assessment_name"},
		Filters: store.Eq(map[string]any{"parent": batch}), OrderBy: "idx"})
	if err != nil {
		return nil, err
	}
	passed := 0
	infos := []document.Doc{}
	for _, as := range assessments {
		info := submittedAssessment(ctx, p, as.Str("assessment_name"), as.Str("assessment_type"), d.Str("email"))
		if _, err := p.Store.Meta(as.Str("assessment_type")); err == nil {
			info["title"], _ = p.Store.Value(ctx, q, as.Str("assessment_type"), as.Str("assessment_name"), "title")
		} else {
			info["title"] = nil
		}
		if info.Str("result") == "Pass" {
			passed++
		}
		infos = append(infos, info)
	}
	d["assessments"] = infos
	avgAssess := 0.0
	if len(assessments) > 0 {
		avgAssess = flt2(float64(passed) / float64(len(assessments)) * 100)
	}
	d["average_assessments_progress"] = numOrZero(avgAssess, len(assessments) > 0)
	if n := len(courses) + len(assessments); n > 0 {
		d["progress"] = flt2((avgCourse*float64(len(courses)) + avgAssess*float64(len(assessments))) / float64(n))
	} else {
		d["progress"] = 0
	}
	return d, nil
}

func fieldsHas(fs []string, f string) bool {
	for _, x := range fs {
		if x == f {
			return true
		}
	}
	return false
}

// numOrZero keeps Python's int 0 for the empty case and a float otherwise.
func numOrZero(v float64, ok bool) any {
	if !ok {
		return 0
	}
	return v
}

// submittedAssessment ports utils.has_submitted_assessment.
func submittedAssessment(ctx context.Context, p *platform.Platform, assessment, typ, member string) document.Doc {
	var doctype, field string
	var notAttempted any = "Not Attempted"
	switch typ {
	case "LMS Assignment":
		doctype, field = "LMS Assignment Submission", "assignment"
	case "LMS Quiz":
		doctype, field, notAttempted = "LMS Quiz Submission", "quiz", 0
	case "LMS Programming Exercise":
		doctype, field = "LMS Programming Exercise Submission", "exercise"
	default:
		return document.Doc{"status": notAttempted, "result": "Failed"}
	}
	q := p.Model.DB(ctx)
	fields := []string{"name", "status"}
	if typ == "LMS Quiz" {
		fields = []string{"name", "percentage"}
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: doctype, Fields: fields,
		Filters: store.Eq(map[string]any{field: assessment, "member": member}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return document.Doc{"status": notAttempted, "result": "Failed"}
	}
	s := rows[0]
	out := document.Doc{"assessment": assessment, "type": typ, "submission": s.Name()}
	if typ == "LMS Quiz" {
		pass, _ := p.Store.Value(ctx, q, "LMS Quiz", assessment, "passing_percentage")
		out["status"] = s["percentage"]
		out["result"] = "Failed"
		if s.Float("percentage") >= document.ToFloat(pass) {
			out["result"] = "Pass"
		}
	} else {
		out["status"], out["result"] = s["status"], s["status"]
	}
	return out
}
