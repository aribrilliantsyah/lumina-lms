package course_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/common"
	"lms/internal/domain/course"
	"lms/internal/perm"
	"lms/internal/store"
)

type fx struct {
	t   *testing.T
	env *apptest.Env
}

func newFx(t *testing.T) *fx {
	env := apptest.New(t, domain.Area{Name: "course", Register: course.Register, Mount: course.Mount})
	return &fx{t: t, env: env}
}

func (f *fx) user(email string, roles ...string) string { return f.env.User(f.t, email, roles...) }

// as returns a request-like context for user with their stored roles.
func (f *fx) as(user string) context.Context {
	if user == "Guest" {
		return actor.With(context.Background(), actor.Guest)
	}
	roles := append(common.RolesOf(context.Background(), f.env.P.Pool, user), "All")
	return actor.With(context.Background(), actor.Actor{User: user, Roles: roles})
}

// course inserts a course with instructor (published unless stated).
func (f *fx) course(title, instructor string, published bool) string {
	pub := 0
	if published {
		pub = 1
	}
	return f.env.Insert(f.t, document.Doc{"doctype": "LMS Course", "title": title, "short_introduction": "x",
		"description": "x", "published": pub, "instructors": []any{map[string]any{"instructor": instructor}}}).Name()
}

func (f *fx) enroll(member, course string) string {
	return f.env.Insert(f.t, document.Doc{"doctype": "LMS Enrollment", "member": member, "course": course, "member_type": "Student"}).Name()
}

func (f *fx) may(user, doctype, name string, pt perm.PType) bool {
	ctx := f.as(user)
	doc, err := f.env.P.Store.Get(ctx, f.env.P.Pool, doctype, name)
	require.NoError(f.t, err)
	doc["doctype"] = doctype
	return f.env.P.Perm.Can(ctx, actor.From(ctx), doctype, pt, doc)
}

func (f *fx) listed(user, doctype string) ([]string, error) {
	rows, err := f.env.P.Model.List(f.as(user), store.ListQuery{Doctype: doctype, Fields: []string{"name"}})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Name())
	}
	return out, nil
}

func (f *fx) value(doctype, name, field string) any {
	v, err := f.env.P.Store.Value(context.Background(), f.env.P.Pool, doctype, name, field)
	require.NoError(f.t, err)
	return v
}
