package assessment_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/assessment"
	"lms/internal/domain/lesson"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
)

var seq atomic.Int64

func uniq(prefix string) string { return fmt.Sprintf("%s %d", prefix, seq.Add(1)) }

type fx struct {
	*apptest.Env
	t *testing.T
}

// newEnv boots assessment plus lesson (which syncs Course Lesson.assessments).
func newEnv(t *testing.T) *fx {
	env := apptest.New(t,
		domain.Area{Name: "assessment", Register: assessment.Register, Mount: assessment.Mount},
		domain.Area{Name: "lesson", Register: lesson.Register, Mount: lesson.Mount})
	return &fx{Env: env, t: t}
}

func (f *fx) user(prefix string, roles ...string) string {
	return f.User(f.t, fmt.Sprintf("%s-%d@example.com", prefix, seq.Add(1)), roles...)
}

func (f *fx) course(instructor string) string {
	d := document.Doc{"doctype": "LMS Course", "title": uniq("Course"), "short_introduction": "x", "description": "x", "published": 1}
	if instructor != "" {
		d["instructors"] = []any{map[string]any{"instructor": instructor}}
	}
	return f.Insert(f.t, d).Name()
}

func (f *fx) chapter(course string) string {
	ch := f.Insert(f.t, document.Doc{"doctype": "Course Chapter", "course": course, "title": uniq("Chapter")}).Name()
	n := f.count(`SELECT count(*) FROM chapter_reference WHERE parent = $1`, course)
	f.exec(`INSERT INTO chapter_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, chapter)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, 'LMS Course', 'chapters', $4)`, store.RandomHash(10), n+1, course, ch)
	return ch
}

func (f *fx) lesson(chapter string, extra document.Doc) string {
	course := f.value(`SELECT course FROM course_chapter WHERE name = $1`, chapter)
	d := document.Doc{"doctype": "Course Lesson", "chapter": chapter, "course": course, "title": uniq("Lesson")}
	for k, v := range extra {
		d[k] = v
	}
	name := f.Insert(f.t, d).Name()
	n := f.count(`SELECT count(*) FROM lesson_reference WHERE parent = $1`, chapter)
	f.exec(`INSERT INTO lesson_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, lesson)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, 'Course Chapter', 'lessons', $4)`, store.RandomHash(10), n+1, chapter, name)
	return name
}

var blockOf = map[string][2]string{"LMS Quiz": {"quiz", "quiz"}, "LMS Assignment": {"assignment", "assignment"}, "LMS Programming Exercise": {"program", "exercise"}}

func blob(doctype, name string) string {
	b := blockOf[doctype]
	out, _ := json.Marshal(map[string]any{"blocks": []any{map[string]any{"type": b[0], "data": map[string]any{b[1]: name}}}})
	return string(out)
}

// place embeds an assessment in a new lesson of course (instructor_content when instructorOnly).
func (f *fx) place(course, doctype, name string, instructorOnly bool) string {
	field := "content"
	if instructorOnly {
		field = "instructor_content"
	}
	return f.lesson(f.chapter(course), document.Doc{field: blob(doctype, name)})
}

func (f *fx) enroll(member, course string) {
	f.Insert(f.t, document.Doc{"doctype": "LMS Enrollment", "member": member, "course": course, "member_type": "Student"})
}

func (f *fx) question(extra document.Doc) string {
	d := document.Doc{"doctype": "LMS Question", "question": uniq("What is"), "type": "Choices",
		"option_1": "A", "is_correct_1": 1, "option_2": "B"}
	for k, v := range extra {
		d[k] = v
	}
	return f.Insert(f.t, d).Name()
}

// quiz inserts a quiz owned (and authored) by owner.
func (f *fx) quiz(owner string, extra document.Doc) string {
	d := document.Doc{"doctype": "LMS Quiz", "title": uniq("Quiz"), "passing_percentage": 50,
		"questions": []any{map[string]any{"question": f.question(nil), "marks": 1}}}
	for k, v := range extra {
		d[k] = v
	}
	return f.InsertAs(f.t, owner, d).Name()
}

func (f *fx) assignment(owner string, extra document.Doc) string {
	d := document.Doc{"doctype": "LMS Assignment", "title": uniq("Assignment"), "type": "Text", "question": "<p>Explain</p>"}
	for k, v := range extra {
		d[k] = v
	}
	return f.InsertAs(f.t, owner, d).Name()
}

func (f *fx) exercise(owner string) string {
	return f.InsertAs(f.t, owner, document.Doc{"doctype": "LMS Programming Exercise", "title": uniq("Exercise"),
		"problem_statement": "<p>x</p>", "language": "Python",
		"test_cases": []any{map[string]any{"input": "2", "expected_output": "3"}, map[string]any{"input": "4", "expected_output": "5", "hidden": 1}}}).Name()
}

func (f *fx) setAuthors(doctype, name string, users ...string) {
	f.exec(`DELETE FROM lms_content_author WHERE parent = $1 AND parenttype = $2`, name, doctype)
	for i, u := range users {
		f.exec(`INSERT INTO lms_content_author(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, author)
			VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, $4, 'authors', $5)`, store.RandomHash(10), i+1, name, doctype, u)
	}
}

func (f *fx) batch(instructor, evaluator string, assessments ...[2]string) string {
	d := document.Doc{"doctype": "LMS Batch", "title": uniq("Batch"), "start_date": "2030-01-01", "end_date": "2030-02-01",
		"start_time": "10:00:00", "end_time": "11:00:00", "timezone": "Asia/Jakarta", "description": "x", "batch_details": "x", "seat_count": 10}
	name := f.Insert(f.t, d).Name()
	if instructor != "" {
		f.exec(`INSERT INTO course_instructor(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, instructor)
			VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, 1, $2, 'LMS Batch', 'instructors', $3)`, store.RandomHash(10), name, instructor)
	}
	if evaluator != "" {
		f.exec(`INSERT INTO batch_course(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, course, evaluator)
			VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, 1, $2, 'LMS Batch', 'courses', $3, $4)`, store.RandomHash(10), name, f.course(""), evaluator)
	}
	for i, a := range assessments {
		f.exec(`INSERT INTO lms_assessment(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, assessment_type, assessment_name)
			VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, 'LMS Batch', 'assessment', $4, $5)`, store.RandomHash(10), i+1, name, a[0], a[1])
	}
	return name
}

func (f *fx) batchEnroll(member, batch string) {
	f.exec(`INSERT INTO lms_batch_enrollment(name, owner, creation, modified, modified_by, docstatus, idx, member, batch)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, 0, $2, $3)`, store.RandomHash(10), member, batch)
}

func (f *fx) exec(sql string, args ...any) {
	_, err := f.P.Pool.Exec(context.Background(), sql, args...)
	require.NoError(f.t, err)
}

func (f *fx) count(sql string, args ...any) int64 {
	var n int64
	require.NoError(f.t, f.P.Pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

func (f *fx) value(sql string, args ...any) string {
	var v *string
	_ = f.P.Pool.QueryRow(context.Background(), sql, args...).Scan(&v)
	if v == nil {
		return ""
	}
	return *v
}

// as returns a non-sudo context for user with their stored roles.
func (f *fx) as(user string) context.Context {
	a := actor.Guest
	if user != "Guest" {
		var roles []string
		rows, err := f.P.Pool.Query(context.Background(), `SELECT role FROM has_role WHERE parent = $1`, user)
		require.NoError(f.t, err)
		for rows.Next() {
			var r string
			require.NoError(f.t, rows.Scan(&r))
			roles = append(roles, r)
		}
		rows.Close()
		a = actor.Actor{User: user, Roles: append(roles, "All")}
	}
	return actor.With(context.Background(), a)
}

// may is frappe.has_permission(doctype, ptype, doc=name).
func (f *fx) may(user, doctype, name string, pt perm.PType) bool {
	ctx := f.as(user)
	d, err := f.P.Store.Get(ctx, f.P.Pool, doctype, name)
	require.NoError(f.t, err)
	return f.P.Perm.Can(ctx, actor.From(ctx), doctype, pt, d)
}

// lists is `name in frappe.get_list(doctype)`.
func (f *fx) lists(user, doctype, name string) bool {
	rows, err := f.P.Model.List(f.as(user), store.ListQuery{Doctype: doctype, Fields: []string{"name"}})
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.Name() == name {
			return true
		}
	}
	return false
}

// update saves values as user through the permission-checked model.
func (f *fx) update(user, doctype, name string, values document.Doc) error {
	_, err := f.P.Model.Update(f.as(user), doctype, name, values)
	return err
}

func (f *fx) sudoAs(user string) context.Context { return model.Sudo(f.as(user)) }

func actorOf(ctx context.Context) actor.Actor { return actor.From(ctx) }

func jsonString(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func listOf(doctype, name string, fields ...string) store.ListQuery {
	return store.ListQuery{Doctype: doctype, Fields: fields, Filters: []store.Filter{{Field: "name", Op: "=", Value: name}}}
}
