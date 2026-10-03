package assessment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/perm"
)

// Ports of test_assessment_submission_scope.py, test_quiz_authorization.py,
// test_quiz_submission_access.py, test_quiz_answer_disclosure.py and
// test_assignment_self_grading.py.

func TestAssessmentSubmissionScope(t *testing.T) {
	f := newEnv(t)
	instructor := f.user("asub-instr", "Course Creator")
	member := f.user("asub-member", "LMS Student")
	outsider := f.user("asub-outsider", "LMS Student")
	evaluator := f.user("asub-eval", "Batch Evaluator")
	sysman := f.user("asub-sysman", "System Manager")
	course := f.course(instructor)
	asg := f.assignment("Administrator", nil)
	f.place(course, "LMS Assignment", asg, false)
	f.enroll(member, course)
	sub := f.InsertAs(t, member, document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg, "member": member, "answer": "The submitted answer.", "type": "Text"}).Name()

	const AS = "LMS Assignment Submission"
	require.True(t, f.may(member, AS, sub, perm.Read))
	require.False(t, f.may(outsider, AS, sub, perm.Read))
	require.True(t, f.lists(member, AS, sub))
	require.False(t, f.lists(outsider, AS, sub))
	require.False(t, f.may(evaluator, AS, sub, perm.Write))
	require.True(t, f.may(instructor, AS, sub, perm.Write))
	require.True(t, f.lists(instructor, AS, sub))
	require.True(t, f.may(sysman, AS, sub, perm.Read))
	require.True(t, f.lists(sysman, AS, sub))
	// a save naming someone else cannot claim the row
	d := f.Get(t, AS, sub)
	d["member"] = outsider
	require.False(t, f.P.Perm.Can(f.as(member), actorOf(f.as(member)), AS, perm.Write, d))

	quiz := f.quiz("Administrator", nil)
	f.place(course, "LMS Quiz", quiz, false)
	qs := f.Insert(t, document.Doc{"doctype": "LMS Quiz Submission", "quiz": quiz, "member": member, "score": 1,
		"score_out_of": 1, "percentage": 100, "passing_percentage": 70}).Name()
	require.True(t, f.may(instructor, "LMS Quiz Submission", qs, perm.Read))
	require.True(t, f.lists(instructor, "LMS Quiz Submission", qs))
	require.False(t, f.lists(outsider, "LMS Quiz Submission", qs))
}

type quizFx struct {
	*fx
	instructor, enrolled, outsider string
	course, quiz, unlinked          string
	questions                      []string
}

func newQuizFx(t *testing.T) *quizFx {
	f := newEnv(t)
	q := &quizFx{fx: f}
	q.instructor = f.user("qinstr", "Course Creator", "Moderator")
	q.enrolled = f.user("qstud", "LMS Student")
	q.outsider = f.user("qout", "LMS Student")
	q.questions = []string{f.question(nil), f.question(nil)}
	rows := []any{}
	for _, n := range q.questions {
		rows = append(rows, map[string]any{"question": n, "marks": 1})
	}
	q.quiz = f.quiz("Administrator", document.Doc{"questions": rows})
	q.unlinked = f.quiz("Administrator", document.Doc{"questions": rows})
	q.course = f.course(q.instructor)
	f.place(q.course, "LMS Quiz", q.quiz, false)
	f.enroll(q.enrolled, q.course)
	return q
}

func TestQuizAuthorization(t *testing.T) {
	q := newQuizFx(t)
	q.exec(`UPDATE lms_quiz SET show_answers = 1 WHERE name = $1`, q.quiz)
	read := func(user, quiz string) *map[string]any {
		var out map[string]any
		q.Login(t, user).Call(t, "lms.lms.utils.get_quiz_with_questions", map[string]any{"quiz": quiz}, &out)
		return &out
	}
	for _, c := range [][2]string{{q.enrolled, q.quiz}, {q.instructor, q.quiz}, {q.instructor, q.unlinked}} {
		out := *read(c[0], c[1])
		require.Len(t, out["questions_by_name"], 2)
		require.Equal(t, c[1], out["quiz"].(map[string]any)["name"])
	}
	cl := q.Login(t, q.outsider)
	cl.Fail(t, "lms.lms.utils.get_quiz_with_questions", map[string]any{"quiz": q.quiz}, "PermissionError")
	cl.Fail(t, "lms.lms.utils.get_quiz_with_questions", map[string]any{"quiz": q.unlinked}, "PermissionError")

	args := map[string]any{"quiz": q.quiz, "question": q.questions[0], "question_type": "Choices", "answers": "[]"}
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.check_answer", args, "PermissionError")
	for _, u := range []string{q.enrolled, q.instructor} {
		var out []int
		q.Login(t, u).Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.check_answer", args, &out)
		require.Equal(t, []int{2, 0, 0, 0, 0, 0, 0, 0, 0, 0}, out)
	}
	var out []int
	args["answers"] = `["A"]`
	q.Login(t, q.enrolled).Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.check_answer", args, &out)
	require.Equal(t, 1, out[0])
	// live checking off: a learner is refused
	q.exec(`UPDATE lms_quiz SET show_answers = 0 WHERE name = $1`, q.quiz)
	q.Login(t, q.enrolled).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.check_answer", args, "PermissionError")
}

func TestQuizSubmissionAccess(t *testing.T) {
	q := newQuizFx(t)
	results := []any{}
	for _, n := range q.questions {
		results = append(results, map[string]any{"question_name": n, "answer": []any{"A"}})
	}
	b, _ := jsonString(results)
	args := map[string]any{"quiz": q.quiz, "results": b}
	q.Login(t, q.outsider).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", args, "PermissionError")
	require.Zero(t, q.count(`SELECT count(*) FROM lms_quiz_submission WHERE member = $1`, q.outsider))

	var out map[string]any
	cl := q.Login(t, q.enrolled)
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", args, &out)
	require.Equal(t, map[string]any{"score": 2.0, "score_out_of": 2.0, "submission": out["submission"], "pass": true, "percentage": 100.0, "is_open_ended": false}, out)

	q.exec(`UPDATE lms_quiz SET max_attempts = 1 WHERE name = $1`, q.quiz)
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", args, "MaximumAttemptsExceededError")

	// is_open_ended_submission
	var open any
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.is_open_ended_submission", map[string]any{"submission": out["submission"]}, &open)
	require.Equal(t, false, open)
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.is_open_ended_submission", map[string]any{"submission": "does-not-exist"}, &open)
	require.Equal(t, false, open)

	// malformed results are a clean validation error
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": q.quiz, "results": "{"}, "ValidationError")
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": q.quiz, "results": `[{"answer":["A"]}]`}, "ValidationError")
}

func TestQuizAnswerDisclosure(t *testing.T) {
	f := newEnv(t)
	mod := f.user("qad-mod", "Moderator")
	author := f.user("qad-auth", "Course Creator")
	student := f.user("qad-stud", "LMS Student")
	course := f.course(author)
	f.enroll(student, course)
	const explanation = "Two and two make four."
	qn := f.question(document.Doc{"option_1": "Three", "is_correct_1": 0, "option_2": "Four", "is_correct_2": 1, "explanation_2": explanation})
	quiz := f.quiz("Administrator", document.Doc{"questions": []any{map[string]any{"question": qn, "marks": 5}}, "show_answers": 0})
	f.place(course, "LMS Quiz", quiz, false)
	row := func(user string) map[string]any {
		var out map[string]any
		f.Login(t, user).Call(t, "lms.lms.utils.get_quiz_with_questions", map[string]any{"quiz": quiz}, &out)
		return out["questions_by_name"].(map[string]any)[qn].(map[string]any)
	}
	r := row(student)
	for k := range r {
		require.NotContains(t, k, "explanation_")
		require.NotContains(t, k, "is_correct_")
	}
	require.Equal(t, explanation, row(mod)["explanation_2"])
	require.Equal(t, explanation, row(author)["explanation_2"])
	f.exec(`UPDATE lms_quiz SET show_answers = 1 WHERE name = $1`, quiz)
	require.Equal(t, explanation, row(student)["explanation_2"])
	f.exec(`UPDATE lms_quiz SET show_answers = 0 WHERE name = $1`, quiz)
	f.Insert(t, document.Doc{"doctype": "LMS Quiz Submission", "quiz": quiz, "member": student, "score": 5, "score_out_of": 5, "percentage": 100, "passing_percentage": 70})
	require.Equal(t, explanation, row(student)["explanation_2"])
}

func TestAssignmentSelfGrading(t *testing.T) {
	f := newEnv(t)
	student := f.user("sg-stud", "LMS Student")
	evaluator := f.user("sg-eval", "Batch Evaluator")
	asg := f.assignment("Administrator", nil)
	f.batch("", evaluator, [2]string{"LMS Assignment", asg})
	mk := func(status string) string {
		d, err := f.P.Model.Insert(f.as(student), document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg,
			"member": student, "answer": "my submission text", "status": status})
		require.NoError(t, err)
		return d.Name()
	}
	name := mk("Pass")
	require.Equal(t, "Not Graded", f.value(`SELECT status FROM lms_assignment_submission WHERE name = $1`, name))
	require.NoError(t, f.update(student, "LMS Assignment Submission", name, document.Doc{"status": "Pass", "comments": "grading myself"}))
	require.Equal(t, "Not Graded", f.value(`SELECT status FROM lms_assignment_submission WHERE name = $1`, name))
	require.NoError(t, f.update(evaluator, "LMS Assignment Submission", name, document.Doc{"status": "Pass"}))
	require.Equal(t, "Pass", f.value(`SELECT status FROM lms_assignment_submission WHERE name = $1`, name))
	// the member is notified of the grade
	require.Equal(t, int64(1), f.count(`SELECT count(*) FROM notification_log WHERE for_user = $1 AND document_name = $2`, student, name))

	// a student may not submit for someone else, nor twice
	_, err := f.P.Model.Insert(f.as(student), document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg, "member": evaluator, "answer": "x"})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
	_, err = f.P.Model.Insert(f.as(student), document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg, "member": student, "answer": "x"})
	require.True(t, compat.IsExc(err, "ValidationError"), "%v", err)

	// get_own_assignment_submission keys on member
	var own any
	f.Login(t, student).Call(t, "lms.lms.api.get_own_assignment_submission", map[string]any{"assignment": asg}, &own)
	require.Equal(t, name, own)
	res := f.Guest().Call(t, "lms.lms.api.get_own_assignment_submission", map[string]any{"assignment": asg}, nil)
	require.Empty(t, res.Message)
}
