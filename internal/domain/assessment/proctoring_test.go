package assessment_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/perm"
)

// Ports of lms/tests/test_proctoring.py, test_quiz_answer_media_privacy.py,
// test_private_file_reattach.py (assignment half), test_assignment_answer_scope.py
// and test_question_field_scope.py.

const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

func violations(n int, sev string) string {
	ev := []any{}
	for i := 0; i < n; i++ {
		ev = append(ev, map[string]any{"eventType": "tab_switch", "severity": sev, "timestamp": "2026-07-01T10:00:00Z"})
	}
	b, _ := json.Marshal(ev)
	return string(b)
}

func TestProctoring(t *testing.T) {
	q := newQuizFx(t)
	q.exec(`UPDATE lms_quiz SET enable_proctoring = 1, max_violations = 3 WHERE name = $1`, q.quiz)
	results, _ := jsonString([]any{map[string]any{"question_name": q.questions[0], "answer": []any{"A"}}, map[string]any{"question_name": q.questions[1], "answer": []any{"B"}}})
	cl := q.Login(t, q.enrolled)
	submit := func(extra map[string]any) string {
		args := map[string]any{"quiz": q.quiz, "results": results}
		for k, v := range extra {
			args[k] = v
		}
		var out map[string]any
		cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", args, &out)
		return out["submission"].(string)
	}
	stored := func(sub, field string) string {
		return q.value(`SELECT `+field+`::text FROM lms_quiz_submission WHERE name = $1`, sub)
	}
	logs := func(sub string) int64 {
		return q.count(`SELECT count(*) FROM lms_quiz_violation_log WHERE quiz_submission = $1`, sub)
	}

	// violation_count is derived from the events, not the reported number
	require.Equal(t, "2", stored(submit(map[string]any{"violation_count": 2}), "violation_count"))
	require.Equal(t, "2", stored(submit(map[string]any{"violation_count": 0, "violation_events": violations(2, "violation")}), "violation_count"))
	require.Equal(t, "1", stored(submit(map[string]any{"violation_count": 99, "violation_events": violations(1, "violation")}), "violation_count"))
	mixed := `[{"eventType":"tab_switch","severity":"violation","timestamp":"2026-07-01T10:00:00Z"},{"event_type":"no_face","severity":"warning","timestamp":"2026-07-01T10:01:00Z"},{"eventType":"bogus"},"x"]`
	sub := submit(map[string]any{"violation_count": 2, "violation_events": mixed})
	require.Equal(t, "1", stored(sub, "violation_count"))
	require.Equal(t, int64(2), logs(sub))

	// the reason must be backed by the logged violations
	require.Equal(t, "max_violations", stored(submit(map[string]any{"submission_reason": "max_violations", "violation_events": violations(3, "violation")}), "submission_reason"))
	require.Equal(t, "manual", stored(submit(map[string]any{"submission_reason": "max_violations", "violation_events": violations(1, "violation")}), "submission_reason"))
	require.Equal(t, "max_violations", stored(submit(map[string]any{"submission_reason": "manual", "violation_events": violations(3, "violation")}), "submission_reason"))
	require.Equal(t, "manual", stored(submit(map[string]any{"submission_reason": "<script>alert(1)</script>"}), "submission_reason"))

	// invalid JSON is a validation error
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": q.quiz, "results": results, "violation_events": "{"}, "ValidationError")
	cl.Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": q.quiz, "results": results, "violation_events": `{"a":1}`}, "ValidationError")

	// frames become private files on their own log row, readable through the submission
	frame := "data:image/png;base64," + onePixelPNG
	withFrame := fmt.Sprintf(`[{"eventType":"no_face","severity":"warning","timestamp":"2026-07-01T09:00:00Z","frame":%q},{"eventType":"tab_switch","severity":"violation","timestamp":"2026-07-01T09:01:00Z"}]`, frame)
	sub = submit(map[string]any{"violation_events": withFrame})
	var got []map[string]any
	cl.Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_quiz_violation_logs", map[string]any{"submission": sub}, &got)
	require.Len(t, got, 2)
	require.Equal(t, "no_face", got[0]["event_type"])
	require.Equal(t, "warning", got[0]["severity"])
	require.Equal(t, "violation", got[1]["severity"])
	require.Nil(t, got[1]["frame"])
	url, _ := got[0]["frame"].(string)
	require.True(t, strings.HasPrefix(url, "/private/files/"), url)
	require.True(t, q.App.Files.CanRead(q.as("Administrator"), actorOf(q.as("Administrator")), url))
	require.False(t, q.App.Files.CanRead(q.as(q.outsider), actorOf(q.as(q.outsider)), url))

	// readers: owner and admin; an unrelated student is refused; unknown is a validation error
	q.Login(t, "Administrator").Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_quiz_violation_logs", map[string]any{"submission": sub}, &got)
	require.Len(t, got, 2)
	q.Login(t, q.outsider).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_quiz_violation_logs", map[string]any{"submission": sub}, "PermissionError")
	q.Login(t, "Administrator").Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.get_quiz_violation_logs", map[string]any{"submission": "nonexistent-xyz"}, "ValidationError")

	// events are ignored when proctoring is off
	q.exec(`UPDATE lms_quiz SET enable_proctoring = 0 WHERE name = $1`, q.quiz)
	sub = submit(map[string]any{"violation_count": 5, "submission_reason": "max_violations", "violation_events": violations(5, "violation")})
	require.Equal(t, "0", stored(sub, "violation_count"))
	require.Equal(t, "manual", stored(sub, "submission_reason"))
	require.Zero(t, logs(sub))
}

func TestQuizAnswerMediaPrivacy(t *testing.T) {
	f := newEnv(t)
	learner := f.user("mp-learner", "LMS Student")
	onlooker := f.user("mp-other", "LMS Student")
	author := f.user("mp-qauth", "Course Creator")
	q := f.Insert(t, document.Doc{"doctype": "LMS Question", "question": uniq("Show your working"), "type": "Open Ended"}).Name()
	course := f.course(author)
	quiz := f.quiz("Administrator", document.Doc{"passing_percentage": 0, "questions": []any{map[string]any{"question": q, "marks": 5}}})
	f.place(course, "LMS Quiz", quiz, false)
	f.enroll(learner, course)
	f.enroll(onlooker, course)

	answer := `<p>see</p><img src="data:image/png;filename=working.png,` + onePixelPNG + `"><script>alert(1)</script>`
	results, _ := jsonString([]any{map[string]any{"question_name": q, "answer": []any{answer}}})
	var out map[string]any
	f.Login(t, learner).Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": quiz, "results": results}, &out)
	require.Equal(t, true, out["is_open_ended"])
	sub := out["submission"].(string)
	stored := f.value(`SELECT answer FROM lms_quiz_result WHERE parent = $1`, sub)
	require.NotContains(t, stored, "<script")
	url := strings.SplitN(strings.SplitN(stored, `src="`, 2)[1], `"`, 2)[0]
	require.True(t, strings.HasPrefix(url, "/private/files/"), url)
	require.Equal(t, "1", f.value(`SELECT is_private::text FROM file WHERE file_url = $1`, url))
	require.Equal(t, "LMS Quiz Submission", f.value(`SELECT attached_to_doctype FROM file WHERE file_url = $1`, url))
	require.Equal(t, sub, f.value(`SELECT attached_to_name FROM file WHERE file_url = $1`, url))
	can := func(u string) bool { return f.App.Files.CanRead(f.as(u), actorOf(f.as(u)), url) }
	require.True(t, can(learner))
	require.False(t, can(onlooker))
	require.True(t, can("Administrator"))
	require.True(t, can(author)) // the grader, through the submission

	// a non-image data URI is refused outright
	bad, _ := jsonString([]any{map[string]any{"question_name": q, "answer": []any{`<img src="data:text/html,PGgxPg==">`}}})
	f.Login(t, onlooker).Fail(t, "lms.lms.doctype.lms_quiz.lms_quiz.submit_quiz", map[string]any{"quiz": quiz, "results": bad}, "ValidationError")
	var open bool
	f.Login(t, learner).Call(t, "lms.lms.doctype.lms_quiz.lms_quiz.is_open_ended_submission", map[string]any{"submission": sub}, &open)
	require.True(t, open)
}

func TestPrivateFileReattach(t *testing.T) {
	f := newEnv(t)
	student := f.user("pfr-s", "LMS Student")
	victim := f.user("pfr-v", "LMS Student")
	asg := f.assignment("Administrator", nil)
	upload := func(owner, name string) string {
		var out map[string]any
		f.Login(t, owner).Upload(t, name, []byte(owner+name), map[string]string{"is_private": "1"}).Decode(t, &out)
		return out["file_url"].(string)
	}
	attached := func(url string) string {
		return f.value(`SELECT coalesce(attached_to_name,'') FROM file WHERE file_url = $1`, url)
	}
	submit := func(values document.Doc) (string, error) {
		d := document.Doc{"doctype": "LMS Assignment Submission", "assignment": asg, "answer": "<p>answer</p>"}
		for k, v := range values {
			d[k] = v
		}
		f.exec(`DELETE FROM lms_assignment_submission WHERE member = $1`, student)
		out, err := f.P.Model.Insert(f.as(student), d)
		if err != nil {
			return "", err
		}
		return out.Name(), nil
	}
	secret := upload(victim, "secret.txt")
	own1 := upload(student, "own-one.txt")
	own2 := upload(student, "own-two.txt")
	name, err := submit(document.Doc{"answer": `<p><img src="` + own1 + `"><img src="` + secret + `"><img src="` + own2 + `"></p>`})
	require.NoError(t, err)
	require.Equal(t, name, attached(own1))
	require.Equal(t, name, attached(own2))
	require.Empty(t, attached(secret))
	require.False(t, f.App.Files.CanRead(f.as(student), actorOf(f.as(student)), secret))

	// a file attached elsewhere is not moved
	f.exec(`UPDATE file SET attached_to_doctype = 'User', attached_to_name = $1 WHERE file_url = $2`, victim, secret)
	_, err = submit(document.Doc{"answer": `<img src="` + secret + `">`})
	require.NoError(t, err)
	require.Equal(t, victim, attached(secret))

	// the attachment field cannot name another user's file
	secret2 := upload(victim, "secret2.txt")
	_, err = submit(document.Doc{"assignment_attachment": secret2})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
	ownEssay := upload(student, "essay.txt")
	name, err = submit(document.Doc{"assignment_attachment": ownEssay})
	require.NoError(t, err)

	// an evaluator of a batch running the assignment grades it
	ev := f.user("pfr-e", "Batch Evaluator")
	f.batch("", ev, [2]string{"LMS Assignment", asg})
	require.NoError(t, f.update(ev, "LMS Assignment Submission", name, document.Doc{"status": "Pass"}))
	require.Equal(t, "Pass", f.value(`SELECT status FROM lms_assignment_submission WHERE name = $1`, name))
}

func TestAssignmentAnswerScope(t *testing.T) {
	f := newEnv(t)
	student := f.user("aas-s", "LMS Student")
	course := f.course("")
	const model = "<p>The model answer.</p>"
	asg := f.assignment("Administrator", document.Doc{"answer": model})
	f.place(course, "LMS Assignment", asg, false)
	f.enroll(student, course)
	graders := []string{f.user("aas-m", "Moderator"), f.user("aas-sm", "System Manager")}
	creator := f.user("aas-c", "Course Creator")
	f.setAuthors("LMS Assignment", asg, creator)
	graders = append(graders, creator)

	read := func(user, method string) map[string]any {
		var out map[string]any
		args := map[string]any{"doctype": "LMS Assignment", "name": asg}
		f.Login(t, user).Call(t, method, args, &out)
		return out
	}
	for _, g := range graders {
		require.Equal(t, model, read(g, "frappe.client.get")["answer"], g)
		require.Equal(t, model, read(g, "lms.lms.utils.get_assignment")["answer"], g)
		rows, err := f.P.Model.List(f.as(g), listOf("LMS Assignment", asg, "name", "answer"))
		require.NoError(t, err)
		require.Equal(t, model, rows[0]["answer"], g)
	}
	doc := read(student, "frappe.client.get")
	require.NotContains(t, doc, "answer")
	require.Equal(t, "<p>Explain</p>", doc["question"])
	ep := read(student, "lms.lms.utils.get_assignment")
	require.Contains(t, ep, "answer")
	require.Nil(t, ep["answer"])
	require.Equal(t, doc["title"], ep["title"])
	require.Contains(t, ep, "schedule_block_reason")
	rows, err := f.P.Model.List(f.as(student), listOf("LMS Assignment", asg, "name", "answer"))
	require.NoError(t, err)
	require.Equal(t, asg, rows[0]["name"])
	require.Nil(t, rows[0]["answer"])
}

func TestQuestionFieldScope(t *testing.T) {
	f := newEnv(t)
	author := f.user("qfs-a", "Course Creator")
	dt, err := f.P.Store.Meta("LMS Question")
	require.NoError(t, err)
	for i := 1; i <= 10; i++ {
		fl, _ := dt.Field(fmt.Sprintf("explanation_%d", i))
		require.Equal(t, 1, fl.Permlevel)
		cf, _ := dt.Field(fmt.Sprintf("is_correct_%d", i))
		require.Equal(t, 0, cf.Permlevel)
	}
	q, err := f.P.Model.Insert(f.as(author), document.Doc{"doctype": "LMS Question", "question": uniq("Q") + "?", "type": "Choices",
		"option_1": "A", "is_correct_1": 1, "explanation_1": "because", "option_2": "B"})
	require.NoError(t, err)
	require.Equal(t, "because", f.value(`SELECT explanation_1 FROM lms_question WHERE name = $1`, q.Name()))
	require.NoError(t, f.update(author, "LMS Question", q.Name(), document.Doc{"explanation_1": "edited"}))
	require.Equal(t, "edited", f.value(`SELECT explanation_1 FROM lms_question WHERE name = $1`, q.Name()))
	var got map[string]any
	f.Login(t, author).Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Question", "name": q.Name()}, &got)
	require.Equal(t, "edited", got["explanation_1"])
	require.True(t, f.may(author, "LMS Question", q.Name(), perm.Read))
}

var _ = base64.StdEncoding
