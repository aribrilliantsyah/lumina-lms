package assessment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/store"
)

// Ports of lms/lms/test_programming_exercise_privacy.py, test_assessment_naming.py
// and test_assessment_urls.py, plus happy paths of the exercise and progress methods.

func TestProgrammingExercisePrivacy(t *testing.T) {
	f := newEnv(t)
	student := f.user("pe-stud", "LMS Student")
	author := f.user("pe-auth", "Course Creator", "Moderator")
	course := f.course(author)
	f.enroll(student, course)
	ex := f.InsertAs(t, author, document.Doc{"doctype": "LMS Programming Exercise", "title": uniq("Add"), "language": "Python",
		"problem_statement": "<p>Add two integers.</p>", "starter_code": "print()",
		"test_cases": []any{map[string]any{"input": "2 3", "expected_output": "5", "hidden": 0}, map[string]any{"input": "0 0", "expected_output": "0", "hidden": 1}}}).Name()
	f.place(course, "LMS Programming Exercise", ex, false)

	// a new test case is hidden by default
	def := f.exercise(author)
	require.Equal(t, "1", f.value(`SELECT hidden::text FROM lms_test_case WHERE parent = $1 AND input = '2'`, def))

	var got map[string]any
	scl := f.Login(t, student)
	scl.Call(t, "lms.lms.api.get_programming_exercise", map[string]any{"exercise": ex}, &got)
	cases := got["test_cases"].([]any)
	require.Equal(t, "5", cases[0].(map[string]any)["expected_output"])
	require.Nil(t, cases[1].(map[string]any)["expected_output"])
	require.Equal(t, "0 0", cases[1].(map[string]any)["input"])
	require.Equal(t, "print()", got["starter_code"])

	acl := f.Login(t, author)
	acl.Call(t, "lms.lms.api.get_programming_exercise", map[string]any{"exercise": ex}, &got)
	require.Equal(t, "0", got["test_cases"].([]any)[1].(map[string]any)["expected_output"])
	acl.Fail(t, "lms.lms.api.get_programming_exercise", map[string]any{"exercise": []any{"x"}}, "ValidationError")

	// evaluate
	var res []map[string]any
	acl.Call(t, "lms.lms.api.evaluate_programming_exercise", map[string]any{"exercise": ex, "outputs": []any{"5", "1"}}, &res)
	require.Equal(t, "Passed", res[0]["status"])
	require.Equal(t, "Failed", res[1]["status"])
	acl.Call(t, "lms.lms.api.evaluate_programming_exercise", map[string]any{"exercise": ex, "outputs": []any{" 5\n", "0 "}}, &res)
	require.Equal(t, "Passed", res[0]["status"])
	require.Equal(t, "Passed", res[1]["status"])
	scl.Call(t, "lms.lms.api.evaluate_programming_exercise", map[string]any{"exercise": ex, "outputs": []any{"5", "1"}}, &res)
	require.Equal(t, "Failed", res[1]["status"])
	require.Nil(t, res[1]["expected_output"])
	scl.Fail(t, "lms.lms.api.evaluate_programming_exercise", map[string]any{"exercise": ex, "outputs": 5}, "ValidationError")
	scl.Fail(t, "lms.lms.api.evaluate_programming_exercise", map[string]any{"exercise": ex, "outputs": []any{"5"}}, "ValidationError")

	// the generic read path strips every expected output for a learner
	var doc map[string]any
	scl.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Programming Exercise", "name": ex}, &doc)
	for _, c := range doc["test_cases"].([]any) {
		require.NotContains(t, c.(map[string]any), "expected_output")
	}
	acl.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Programming Exercise", "name": ex}, &doc)
	require.Equal(t, "5", doc["test_cases"].([]any)[0].(map[string]any)["expected_output"])

	// an outsider cannot read the exercise at all
	f.Login(t, f.user("pe-out", "LMS Student")).Fail(t, "lms.lms.api.get_programming_exercise", map[string]any{"exercise": ex}, "PermissionError")
}

func TestProgrammingExerciseSubmissions(t *testing.T) {
	f := newEnv(t)
	ev := f.user("pes-eval", "Batch Evaluator")
	other := f.user("pes-other", "Batch Evaluator")
	student := f.user("pes-stud", "LMS Student")
	ex := f.exercise("Administrator")
	cases := []any{map[string]any{"input": "2", "expected_output": "3", "output": "3", "status": "Passed"}}
	cl := f.Login(t, ev)
	var name string
	cl.Call(t, "lms.lms.api.create_programming_exercise_submission", map[string]any{"exercise": ex, "submission": "new", "code": "print(3)", "test_cases": cases}, &name)
	require.Equal(t, "Passed", f.value(`SELECT status FROM lms_programming_exercise_submission WHERE name = $1`, name))
	require.Equal(t, ev, f.value(`SELECT member FROM lms_programming_exercise_submission WHERE name = $1`, name))

	cases = append(cases, map[string]any{"input": "4", "expected_output": "5", "output": "4", "status": "Failed"})
	cl.Call(t, "lms.lms.api.create_programming_exercise_submission", map[string]any{"exercise": ex, "submission": name, "code": "print(4)", "test_cases": cases}, nil)
	require.Equal(t, "Failed", f.value(`SELECT status FROM lms_programming_exercise_submission WHERE name = $1`, name))
	require.Equal(t, int64(2), f.count(`SELECT count(*) FROM lms_test_case_submission WHERE parent = $1`, name))

	f.Login(t, other).Fail(t, "lms.lms.api.create_programming_exercise_submission", map[string]any{"exercise": ex, "submission": name, "code": "x", "test_cases": cases}, "PermissionError")
	f.Login(t, student).Fail(t, "lms.lms.api.create_programming_exercise_submission", map[string]any{"exercise": ex, "submission": "new", "code": "x", "test_cases": cases}, "PermissionError")
	f.Login(t, student).Fail(t, "lms.lms.api.delete_programming_exercise", map[string]any{"exercise": ex}, "PermissionError")

	cl.Call(t, "lms.lms.api.delete_programming_exercise", map[string]any{"exercise": ex}, nil)
	require.False(t, f.Exists("LMS Programming Exercise", ex))
	require.False(t, f.Exists("LMS Programming Exercise Submission", name))
}

func TestAssessmentNaming(t *testing.T) {
	f := newEnv(t)
	for _, dt := range []string{"LMS Assignment", "LMS Programming Exercise", "LMS Quiz"} {
		title := uniq("Weekly Essay")
		var name string
		switch dt {
		case "LMS Assignment":
			name = f.assignment("Administrator", document.Doc{"title": title})
		case "LMS Quiz":
			name = f.quiz("Administrator", document.Doc{"title": title})
		default:
			name = f.Insert(t, document.Doc{"doctype": dt, "title": title, "language": "Python", "problem_statement": "x",
				"test_cases": []any{map[string]any{"input": "2", "expected_output": "3"}}}).Name()
		}
		require.Equal(t, store.Slugify(title), name, dt)
	}
	title := uniq("Weekly Essay")
	first := f.assignment("Administrator", document.Doc{"title": title})
	second := f.assignment("Administrator", document.Doc{"title": title})
	require.Equal(t, first+"-2", second)
	require.NoError(t, f.update("Administrator", "LMS Assignment", first, document.Doc{"title": "Fortnightly"}))
	require.True(t, f.Exists("LMS Assignment", first))
	require.NotEqual(t, "new", f.assignment("Administrator", document.Doc{"title": "New"}))
	require.Equal(t, "submissions", f.assignment("Administrator", document.Doc{"title": "Submissions"}))

	// an exercise needs a test case
	_, err := f.P.Model.Insert(f.Ctx, document.Doc{"doctype": "LMS Programming Exercise", "title": uniq("E"), "language": "Python", "problem_statement": "x"})
	require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
}

func TestAssessmentURLs(t *testing.T) {
	f := newEnv(t)
	student := f.user("au-stud", "LMS Student")
	quiz := f.quiz("Administrator", nil)
	asg := f.assignment("Administrator", nil)
	ex := f.exercise("Administrator")
	batch := f.batch("", "", [2]string{"LMS Quiz", quiz}, [2]string{"LMS Assignment", asg}, [2]string{"LMS Programming Exercise", ex})
	f.batchEnroll(student, batch)
	cl := f.Login(t, student)
	get := func() []map[string]any {
		var out []map[string]any
		cl.Call(t, "lms.lms.utils.get_assessments", map[string]any{"batch": batch}, &out)
		return out
	}
	rows := get()
	require.Len(t, rows, 3)
	require.Equal(t, "/quiz/"+quiz, rows[0]["url"])
	require.Equal(t, "/quizzes/edit/"+quiz, rows[0]["edit_url"])
	require.Equal(t, "Not Attempted", rows[0]["status"])
	require.Equal(t, "red", rows[0]["color"])
	require.Equal(t, "/lms/assignment-submission/"+asg+"/new", rows[1]["url"])
	require.Equal(t, "/assignments/edit/"+asg, rows[1]["edit_url"])
	require.Equal(t, "/programming-exercise-submission/"+ex+"/new", rows[2]["edit_url"])

	qs := f.Insert(t, document.Doc{"doctype": "LMS Quiz Submission", "quiz": quiz, "member": student, "score": 1, "score_out_of": 1, "percentage": 100, "passing_percentage": 50}).Name()
	as := f.InsertAs(t, student, document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg, "member": student, "answer": "<p>A tuple is immutable.</p>"}).Name()
	es := f.Insert(t, document.Doc{"doctype": "LMS Programming Exercise Submission", "exercise": ex, "member": student, "code": "print(1)"}).Name()
	rows = get()
	require.Equal(t, "/quiz-submission/"+qs, rows[0]["url"])
	require.Equal(t, true, rows[0]["completed"])
	require.Equal(t, 100.0, rows[0]["status"])
	require.Equal(t, "/lms/assignment-submission/"+asg+"/"+as, rows[1]["url"])
	require.Equal(t, "Not Graded", rows[1]["status"])
	require.Equal(t, "/programming-exercise-submission/"+ex+"/"+es, rows[2]["edit_url"])

	f.Login(t, f.user("au-out", "LMS Student")).Fail(t, "lms.lms.utils.get_assessments", map[string]any{"batch": batch}, "ValidationError")
}

func TestCourseAssessmentProgress(t *testing.T) {
	f := newEnv(t)
	instructor := f.user("cap-instr", "Course Creator")
	student := f.user("cap-stud", "LMS Student")
	course := f.course(instructor)
	quiz := f.quiz("Administrator", nil)
	asg := f.assignment("Administrator", nil)
	ex := f.exercise("Administrator")
	f.place(course, "LMS Quiz", quiz, false)
	f.place(course, "LMS Assignment", asg, false)
	f.place(course, "LMS Programming Exercise", ex, false)
	f.enroll(student, course)
	f.Insert(t, document.Doc{"doctype": "LMS Quiz Submission", "quiz": quiz, "member": student, "score": 1, "score_out_of": 1, "percentage": 100, "passing_percentage": 50})

	var out map[string][]map[string]any
	f.Login(t, instructor).Call(t, "lms.lms.api.get_course_assessment_progress", map[string]any{"course": course, "member": student}, &out)
	require.NotEmpty(t, out["quizzes"][0]["name"]) // a stored submission row, score recomputed from its (empty) results
	require.Equal(t, quiz, out["quizzes"][0]["quiz"])
	require.NotEmpty(t, out["quizzes"][0]["quiz_title"])
	require.Equal(t, map[string]any{"assignment": asg, "assignment_title": f.value(`SELECT title FROM lms_assignment WHERE name = $1`, asg), "status": "Not Submitted"}, out["assignments"][0])
	require.Equal(t, "Not Attempted", out["exercises"][0]["status"])
	f.Login(t, student).Fail(t, "lms.lms.api.get_course_assessment_progress", map[string]any{"course": course, "member": student}, "PermissionError")
}

func TestQuestionAuthoringMethods(t *testing.T) {
	f := newEnv(t)
	author := f.user("qb-auth", "Course Creator")
	student := f.user("qb-stud", "LMS Student")
	q1 := f.question(document.Doc{"marks": 3})
	q2 := f.question(document.Doc{"type": "User Input", "option_1": nil, "is_correct_1": 0, "option_2": nil, "possibility_1": "Paris"})
	quiz := f.quiz("Administrator", document.Doc{"questions": []any{map[string]any{"question": q1, "marks": 3}}})

	cl := f.Login(t, author)
	var meta map[string]map[string]any
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_meta", map[string]any{"questions": `["` + q1 + `","` + q2 + `"]`}, &meta)
	require.Equal(t, map[string]any{"quizzes": 1.0, "type": "Choices", "multiple": 0.0}, meta[q1])
	require.Equal(t, 0.0, meta[q2]["quizzes"])

	var bank []map[string]any
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_bank", map[string]any{"quiz": quiz, "allowed_types": []any{"Choices"}}, &bank)
	found := false
	for _, r := range bank {
		require.Equal(t, "Choices", r["type"])
		if r["name"] == q1 {
			found = true
			require.Equal(t, true, r["already_in_quiz"])
			require.Equal(t, 3.0, r["default_marks"])
		}
	}
	require.True(t, found)
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_bank", map[string]any{"question_type": "User Input", "allowed_types": `["Choices"]`}, &bank)
	require.Empty(t, bank)
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_bank", map[string]any{"search": "zzz-no-match"}, &bank)
	require.Empty(t, bank)

	f.Login(t, student).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_bank", nil, "PermissionError")
	f.Login(t, student).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_question_meta", map[string]any{"questions": "[]"}, "PermissionError")

	// question validation and title propagation
	_, err := f.P.Model.Insert(f.Ctx, document.Doc{"doctype": "LMS Question", "question": "x", "type": "Choices", "option_1": "A", "option_2": "A", "is_correct_1": 1})
	require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
	_, err = f.P.Model.Insert(f.Ctx, document.Doc{"doctype": "LMS Question", "question": "x", "type": "Choices", "option_1": "A", "option_2": "B"})
	require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)
	require.NoError(t, f.update("Administrator", "LMS Question", q1, document.Doc{"question": "Renamed?", "is_correct_2": 1}))
	require.Equal(t, "Renamed?", f.value(`SELECT question_detail FROM lms_quiz_question WHERE question = $1`, q1))
	require.Equal(t, "1", f.value(`SELECT multiple::text FROM lms_question WHERE name = $1`, q1))
	require.Equal(t, "3", f.value(`SELECT total_marks::text FROM lms_quiz WHERE name = $1`, quiz))
}
