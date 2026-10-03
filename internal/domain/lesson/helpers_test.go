package lesson_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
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

func newEnv(t *testing.T) *fx {
	env := apptest.New(t, domain.Area{Name: "lesson", Register: lesson.Register, Mount: lesson.Mount})
	return &fx{Env: env, t: t}
}

func (f *fx) user(email string, roles ...string) string { return f.User(f.t, email, roles...) }

// course creates a course (published unless told otherwise) with instructor.
func (f *fx) course(title, instructor string, published int) string {
	d := document.Doc{"doctype": "LMS Course", "title": uniq(title), "short_introduction": "x", "description": "x",
		"published": published}
	if instructor != "" {
		d["instructors"] = []any{map[string]any{"instructor": instructor}}
	}
	return f.Insert(f.t, d).Name()
}

// chapter creates a chapter and links it into the course outline.
func (f *fx) chapter(course, title string) string {
	ch := f.Insert(f.t, document.Doc{"doctype": "Course Chapter", "course": course, "title": uniq(title)}).Name()
	f.addChapterRef(course, ch)
	return ch
}

func (f *fx) addChapterRef(course, chapter string) {
	n := f.count(`SELECT count(*) FROM chapter_reference WHERE parent = $1`, course)
	f.exec(`INSERT INTO chapter_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, chapter)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, 'LMS Course', 'chapters', $4)`, store.RandomHash(10), n+1, course, chapter)
}

// lesson creates a lesson and appends it to the chapter.
func (f *fx) lesson(chapter, title string, extra document.Doc) string {
	course := f.value(`SELECT course FROM course_chapter WHERE name = $1`, chapter)
	d := document.Doc{"doctype": "Course Lesson", "chapter": chapter, "course": course, "title": uniq(title),
		"content": `{"time":1,"blocks":[{"id":"a","type":"markdown","data":{"text":"hello"}}],"version":"2.29.0"}`}
	for k, v := range extra {
		d[k] = v
	}
	name := f.Insert(f.t, d).Name()
	n := f.count(`SELECT count(*) FROM lesson_reference WHERE parent = $1`, chapter)
	f.exec(`INSERT INTO lesson_reference(name, owner, creation, modified, modified_by, docstatus, idx, parent, parenttype, parentfield, lesson)
		VALUES ($1, 'Administrator', now(), now(), 'Administrator', 0, $2, $3, 'Course Chapter', 'lessons', $4)`, store.RandomHash(10), n+1, chapter, name)
	return name
}

func (f *fx) enroll(member, course string) string {
	return f.Insert(f.t, document.Doc{"doctype": "LMS Enrollment", "member": member, "course": course, "member_type": "Student"}).Name()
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

// listed is frappe.get_list(doctype, pluck="name"); ok=false on PermissionError.
func (f *fx) listed(user, doctype string) (map[string]bool, bool) {
	rows, err := f.P.Model.List(f.as(user), store.ListQuery{Doctype: doctype, Fields: []string{"name"}})
	if model.IsPermission(err) {
		return nil, false
	}
	require.NoError(f.t, err)
	out := map[string]bool{}
	for _, r := range rows {
		out[r.Name()] = true
	}
	return out, true
}

func (f *fx) setGuestAccess(on bool) {
	v := "0"
	if on {
		v = "1"
	}
	f.exec(`DELETE FROM singles WHERE doctype = 'LMS Settings' AND field = 'allow_guest_access'`)
	f.exec(`INSERT INTO singles(doctype, field, value) VALUES ('LMS Settings', 'allow_guest_access', $1)`, v)
}
