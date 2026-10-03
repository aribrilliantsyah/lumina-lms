package assessment

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/perm"
	"lms/internal/schema"
	"lms/internal/store"
)

func (m *module) registerMethods() {
	r := m.p.Methods
	const quizMod = "lms.lms.doctype.lms_quiz.lms_quiz."
	r.Add(quizMod+"submit_quiz", m.submitQuiz)
	r.Add(quizMod+"check_answer", m.checkAnswer)
	r.Add(quizMod+"get_question_bank", m.getQuestionBank)
	r.Add(quizMod+"get_question_meta", m.getQuestionMeta)
	r.Add(quizMod+"get_quiz_violation_logs", m.getQuizViolationLogs)
	r.Add(quizMod+"is_open_ended_submission", m.isOpenEndedSubmission)

	r.Add("lms.lms.utils.get_quiz_with_questions", m.getQuizWithQuestions)
	r.Add("lms.lms.utils.get_assignment", m.getAssignment)
	r.Add("lms.lms.utils.get_assessments", m.getAssessments)

	r.AddGuest("lms.lms.api.get_own_assignment_submission", m.getOwnAssignmentSubmission)
	r.Add("lms.lms.api.get_course_assessment_progress", m.getCourseAssessmentProgress)
	r.Add("lms.lms.api.get_programming_exercise", m.getProgrammingExercise)
	r.Add("lms.lms.api.evaluate_programming_exercise", m.evaluateProgrammingExercise)
	r.Add("lms.lms.api.create_programming_exercise_submission", m.createExerciseSubmission)
	r.Add("lms.lms.api.delete_programming_exercise", m.deleteProgrammingExercise)
}

// stringArg enforces Python's isinstance(x, str) guards.
func stringArg(a compat.Args, k, msg string) (string, error) {
	s, ok := a[k].(string)
	if !ok {
		return "", compat.Validation("%s", msg)
	}
	return s, nil
}

// canViewQuizAnswers is utils.can_view_quiz_answers.
func (m *module) canViewQuizAnswers(ctx context.Context, a actor.Actor, quiz string, showAnswers bool) bool {
	if privileged(a) || showAnswers {
		return true
	}
	return exists(ctx, m.p.Model.DB(ctx), `SELECT 1 FROM lms_quiz_submission WHERE quiz = $1 AND member = $2`, quiz, a.User)
}

func (m *module) getQuizWithQuestions(c *echo.Context, a compat.Args) (any, error) {
	ctx, act := common.Ctx(c), common.Actor(c)
	quiz, err := stringArg(a, "quiz", "Quiz must be a string.")
	if err != nil {
		return nil, err
	}
	if !m.canAccessQuiz(ctx, quiz, act.User) {
		m.p.Log.Warn("Quiz access denied", "user", act.User, "quiz", quiz)
		return nil, compat.Permission("You are not authorized to view this quiz.")
	}
	q := m.p.Model.DB(ctx)
	doc, err := m.p.Store.Get(ctx, q, dtQuiz, quiz)
	if err != nil {
		return nil, err
	}
	doc = enrichSchedule(doc)
	byName := map[string]any{}
	if doc["schedule_block_reason"] != nil && !privileged(act) {
		doc["questions"] = []document.Doc{}
	} else {
		var names []string
		for _, row := range doc.Children("questions") {
			if n := row.Str("question"); n != "" {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			fields := []string{"name", "question", "type", "multiple"}
			for i := 1; i <= 10; i++ {
				fields = append(fields, optionField(i))
			}
			if m.canViewQuizAnswers(ctx, act, quiz, doc.Bool("show_answers")) {
				for i := 1; i <= 10; i++ {
					fields = append(fields, explanationField(i))
				}
			}
			rows, err := m.p.Store.List(ctx, q, store.ListQuery{Doctype: dtQuestion, Fields: fields,
				Filters: []store.Filter{{Field: "name", Op: "in", Value: anySlice(names)}}})
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				byName[r.Name()] = r
			}
		}
	}
	return map[string]any{"quiz": doc, "questions_by_name": byName}, nil
}

func anySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func (m *module) getAssignment(c *echo.Context, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	name, err := stringArg(a, "name", "Assignment must be a string.")
	if err != nil {
		return nil, err
	}
	doc, err := m.p.Model.Get(ctx, dtAssignment, name)
	if err != nil {
		return nil, err
	}
	// as_dict() keeps a field withheld by apply_fieldlevel_read_permissions as None.
	if dt, err := m.p.Store.Meta(dtAssignment); err == nil {
		for _, f := range dt.DataFields() {
			if _, ok := doc[f.Fieldname]; !ok {
				doc[f.Fieldname] = nil
			}
		}
	}
	return enrichSchedule(doc), nil
}

func (m *module) getAssessments(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	q := m.p.Model.DB(ctx)
	batch := a.String("batch")
	enrolled := exists(ctx, q, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, user)
	if !enrolled && !access.CanModifyBatch(ctx, q, batch, user) {
		return nil, compat.Validation("You are not authorized to view the assessments of this batch.")
	}
	rows, err := queryMaps(ctx, q, `SELECT name, assessment_type, assessment_name FROM lms_assessment WHERE parent = $1 ORDER BY idx`, batch)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		switch r.Str("assessment_type") {
		case dtAssignment:
			m.assignmentDetails(ctx, q, r, user)
		case dtQuiz:
			m.quizDetails(ctx, q, r, user)
		case dtExercise:
			m.exerciseDetails(ctx, q, r, user)
		}
	}
	return rows, nil
}

func (m *module) assignmentDetails(ctx context.Context, q store.DB, r document.Doc, member string) {
	name := r.Str("assessment_name")
	r["title"] = nullable(scalar(ctx, q, `SELECT title FROM lms_assignment WHERE name = $1`, name))
	sub, _ := queryMap(ctx, q, `SELECT name, status, comments FROM lms_assignment_submission WHERE member = $1 AND assignment = $2 ORDER BY creation DESC LIMIT 1`, member, name)
	r["completed"] = false
	subName := "new"
	if sub != nil {
		r["submission"] = sub
		r["completed"] = true
		r["status"] = sub["status"]
		subName = sub.Str("name")
	} else {
		r["status"] = "Not Attempted"
		r["color"] = "red"
	}
	r["edit_url"] = "/assignments/edit/" + name
	r["url"] = common.LMSRoute(m.p, fmt.Sprintf("assignment-submission/%s/%s", name, subName))
}

func (m *module) quizDetails(ctx context.Context, q store.DB, r document.Doc, member string) {
	name := r.Str("assessment_name")
	r["title"] = nullable(scalar(ctx, q, `SELECT title FROM lms_quiz WHERE name = $1`, name))
	subs, _ := queryMaps(ctx, q, `SELECT name, score, percentage FROM lms_quiz_submission WHERE member = $1 AND quiz = $2 ORDER BY percentage DESC NULLS LAST`, member, name)
	if len(subs) > 0 {
		s := subs[0]
		r["submission"] = s
		r["completed"] = true
		if s.Int("percentage") != 0 {
			r["status"] = s["percentage"]
		} else {
			r["status"] = s["score"]
		}
		r["url"] = "/quiz-submission/" + s.Str("name")
	} else {
		r["status"] = "Not Attempted"
		r["color"] = "red"
		r["completed"] = false
		r["url"] = "/quiz/" + name
	}
	r["edit_url"] = "/quizzes/edit/" + name
}

func (m *module) exerciseDetails(ctx context.Context, q store.DB, r document.Doc, member string) {
	name := r.Str("assessment_name")
	r["title"] = nullable(scalar(ctx, q, `SELECT title FROM lms_programming_exercise WHERE name = $1`, name))
	sub, _ := queryMap(ctx, q, `SELECT name, status FROM lms_programming_exercise_submission WHERE member = $1 AND exercise = $2 ORDER BY creation DESC LIMIT 1`, member, name)
	if sub != nil {
		r["submission"] = sub
		r["completed"] = true
		r["status"] = sub["status"]
		r["edit_url"] = fmt.Sprintf("/programming-exercise-submission/%s/%s", name, sub.Str("name"))
	} else {
		r["status"] = "Not Attempted"
		r["color"] = "red"
		r["completed"] = false
		r["edit_url"] = fmt.Sprintf("/programming-exercise-submission/%s/new", name)
	}
}

func (m *module) getOwnAssignmentSubmission(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	assignment, err := stringArg(a, "assignment", "Assignment must be a string.")
	if err != nil {
		return nil, err
	}
	return nullable(scalar(ctx, m.p.Model.DB(ctx), `SELECT name FROM lms_assignment_submission WHERE assignment = $1 AND member = $2 ORDER BY creation LIMIT 1`, assignment, user)), nil
}

func (m *module) getCourseAssessmentProgress(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	q := m.p.Model.DB(ctx)
	course, member := a.String("course"), a.String("member")
	if !access.CanModifyCourse(ctx, q, course, user) {
		return nil, compat.Permission("You do not have permission to access this course's assessment data.")
	}
	progress := func(typ, table, field, titleTable string, cols string, missing func(name any) document.Doc) []any {
		out := []any{}
		for _, name := range m.assessmentFromLesson(ctx, course, typ) {
			row, _ := queryMap(ctx, q, `SELECT `+cols+` FROM `+table+` WHERE `+field+` IS NOT DISTINCT FROM $1 AND member = $2 ORDER BY creation DESC LIMIT 1`, name, member)
			if row != nil {
				out = append(out, row)
				continue
			}
			d := missing(name)
			d["title"] = nullable(scalar(ctx, q, `SELECT title FROM `+titleTable+` WHERE name = $1`, document.ToString(name)))
			out = append(out, d)
		}
		return out
	}
	quizzes := progress("quiz", "lms_quiz_submission", "quiz", "lms_quiz", "name, score, percentage, quiz, quiz_title", func(n any) document.Doc {
		return document.Doc{"quiz": n, "score": 0, "percentage": 0}
	})
	for _, x := range quizzes {
		renameTitle(x, "quiz_title")
	}
	assignments := progress("assignment", "lms_assignment_submission", "assignment", "lms_assignment", "name, status, assignment, assignment_title", func(n any) document.Doc {
		return document.Doc{"assignment": n, "status": "Not Submitted"}
	})
	for _, x := range assignments {
		renameTitle(x, "assignment_title")
	}
	exercises := progress("program", "lms_programming_exercise_submission", "exercise", "lms_programming_exercise", "name, status, exercise, exercise_title", func(n any) document.Doc {
		return document.Doc{"exercise": n, "status": "Not Attempted"}
	})
	for _, x := range exercises {
		renameTitle(x, "exercise_title")
	}
	return map[string]any{"quizzes": quizzes, "assignments": assignments, "exercises": exercises}, nil
}

// renameTitle moves the looked-up "title" of a not-attempted row to its key.
func renameTitle(x any, key string) {
	d := x.(document.Doc)
	if t, ok := d["title"]; ok {
		d[key] = t
		delete(d, "title")
	}
}

// --- programming exercises ---------------------------------------------------------

// canReadExpectedOutput is "1 in doc.get_permlevel_access('read')".
func (m *module) canReadExpectedOutput(a actor.Actor) bool {
	dt, err := m.p.Store.Meta(dtExercise)
	if err != nil {
		return false
	}
	return m.p.Perm.Levels(dt, a, perm.Read)[1]
}

func redactExpected(tc document.Doc, author bool) any {
	if tc.Bool("hidden") && !author {
		return nil
	}
	return tc["expected_output"]
}

func (m *module) loadExerciseForRead(ctx context.Context, a compat.Args) (document.Doc, error) {
	name, err := stringArg(a, "exercise", "exercise must be a string")
	if err != nil {
		return nil, err
	}
	doc, err := m.p.Store.Get(ctx, m.p.Model.DB(ctx), dtExercise, name)
	if err != nil {
		return nil, err
	}
	if !m.p.Perm.Can(ctx, actor.From(ctx), dtExercise, perm.Read, doc) {
		return nil, compat.Permission("No permission for %s", dtExercise)
	}
	return doc, nil
}

func (m *module) getProgrammingExercise(c *echo.Context, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	doc, err := m.loadExerciseForRead(ctx, a)
	if err != nil {
		return nil, err
	}
	author := m.canReadExpectedOutput(common.Actor(c))
	cases := []any{}
	for _, tc := range doc.Children("test_cases") {
		cases = append(cases, map[string]any{"idx": tc.Int("idx"), "input": tc["input"], "hidden": tc.Int("hidden"), "expected_output": redactExpected(tc, author)})
	}
	return map[string]any{
		"name": doc.Name(), "title": doc["title"], "language": doc["language"],
		"problem_statement": doc["problem_statement"], "starter_code": doc["starter_code"], "test_cases": cases,
	}, nil
}

func (m *module) evaluateProgrammingExercise(c *echo.Context, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if _, ok := a["exercise"].(string); !ok {
		return nil, compat.Validation("exercise must be a string")
	}
	var outputs []any
	switch v := a["outputs"].(type) {
	case []any:
		outputs = v
	case string:
		if err := a.JSON("outputs", &outputs); err != nil {
			return nil, compat.Validation("outputs must be a list")
		}
	default:
		return nil, compat.Validation("outputs must be a list")
	}
	doc, err := m.loadExerciseForRead(ctx, a)
	if err != nil {
		return nil, err
	}
	cases := doc.Children("test_cases")
	if len(outputs) != len(cases) {
		return nil, compat.Validation("Expected %d outputs, got %d", len(cases), len(outputs))
	}
	author := m.canReadExpectedOutput(common.Actor(c))
	out := []any{}
	for i, tc := range cases {
		produced := strings.TrimSpace(cstr(outputs[i]))
		expected := strings.TrimSpace(tc.Str("expected_output"))
		status := "Failed"
		if produced == expected {
			status = "Passed"
		}
		out = append(out, map[string]any{"idx": tc.Int("idx"), "status": status, "hidden": tc.Int("hidden"),
			"output": produced, "expected_output": redactExpected(tc, author)})
	}
	return out, nil
}

// cstr is frappe cstr: None -> "".
func cstr(v any) string {
	if v == nil {
		return ""
	}
	return document.ToString(v)
}

func exerciseStatus(cases []map[string]any) string {
	if len(cases) == 0 {
		return "Failed"
	}
	for _, tc := range cases {
		s, has := tc["status"]
		if !has {
			s = "Failed"
		}
		if s != "Passed" {
			return "Failed"
		}
	}
	return "Passed"
}

func statusOr(tc map[string]any) any {
	if s, has := tc["status"]; has {
		return s
	}
	return "Failed"
}

func (m *module) createExerciseSubmission(c *echo.Context, a compat.Args) (any, error) {
	ctx, act := common.Ctx(c), common.Actor(c)
	if err := common.OnlyFor(act, common.RoleModerator, common.RoleInstructor, common.RoleEvaluator); err != nil {
		return nil, err
	}
	var cases []map[string]any
	if err := a.JSON("test_cases", &cases); err != nil {
		return nil, compat.Validation("test_cases must be a list")
	}
	exercise, submission, code := a.String("exercise"), a.String("submission"), a.String("code")
	if submission == "new" {
		rows := []document.Doc{}
		for _, tc := range cases {
			rows = append(rows, document.Doc{"input": tc["input"], "output": tc["output"], "expected_output": tc["expected_output"], "status": statusOr(tc)})
		}
		sub, err := m.p.Model.Insert(ctx, document.Doc{"doctype": dtExerciseSubmission, "exercise": exercise,
			"member": act.User, "code": code, "test_cases": rows, "status": exerciseStatus(cases)})
		if err != nil {
			return nil, err
		}
		return sub.Name(), nil
	}
	q := m.p.Model.DB(ctx)
	if scalar(ctx, q, `SELECT member FROM lms_programming_exercise_submission WHERE name = $1`, submission) != act.User {
		return nil, compat.Permission("You do not have permission to update this submission.")
	}
	err := m.p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM lms_test_case_submission WHERE parent = $1`, submission); err != nil {
			return err
		}
		for i, tc := range cases {
			if _, err := tx.Exec(ctx, `INSERT INTO lms_test_case_submission(name, owner, creation, modified, modified_by, docstatus, idx,
				parent, parenttype, parentfield, input, output, expected_output, status)
				VALUES ($1, $2, now(), now(), $2, 0, $3, $4, 'LMS Programming Exercise Submission', 'test_cases', $5, $6, $7, $8)`,
				store.RandomHash(10), act.User, i+1, submission, nilStr(tc["input"]), nilStr(tc["output"]), nilStr(tc["expected_output"]), nilStr(statusOr(tc))); err != nil {
				return err
			}
		}
		return m.p.Store.SetValue(ctx, tx, dtExerciseSubmission, submission, document.Doc{"status": exerciseStatus(cases), "code": code})
	})
	return nil, err
}

func nilStr(v any) any {
	if v == nil {
		return nil
	}
	return document.ToString(v)
}

func (m *module) deleteProgrammingExercise(c *echo.Context, a compat.Args) (any, error) {
	ctx, act := common.Ctx(c), common.Actor(c)
	if err := common.OnlyFor(act, common.RoleModerator, common.RoleInstructor, common.RoleEvaluator); err != nil {
		return nil, err
	}
	exercise := a.String("exercise")
	return nil, m.p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM lms_programming_exercise_submission WHERE exercise = $1`, exercise); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM `+store.QI(schema.TableName(dtExercise))+` WHERE name = $1`, exercise)
		return err
	})
}
