package model_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
	"lms/internal/testutil"
)

func setup(t *testing.T) (*model.Model, context.Context) {
	pool, r := testutil.NewSyncedDB(t)
	return model.New(pool, store.New(r), perm.New(r), hooks.New(), r), context.Background()
}

var student = actor.Actor{User: "s@x.com", Roles: []string{"LMS Student", "All"}}
var mod = actor.Actor{User: "m@x.com", Roles: []string{"Moderator", "All"}}

func course(name string) document.Doc {
	return document.Doc{"doctype": "LMS Course", "name": name, "title": name, "description": "d", "short_introduction": "s"}
}

func TestInsertPermission(t *testing.T) {
	m, ctx := setup(t)
	_, err := m.Insert(actor.With(ctx, student), course("a"))
	require.True(t, compat.IsExc(err, "PermissionError"))
	_, err = m.Insert(actor.With(ctx, mod), course("a"))
	require.NoError(t, err)
}

func TestValidateHookAborts(t *testing.T) {
	m, ctx := setup(t)
	m.Hooks.On("LMS Course", hooks.Validate, func(*hooks.Ctx) error { return compat.Validation("nope") })
	_, err := m.Insert(actor.With(ctx, mod), course("a"))
	require.Error(t, err)
	require.False(t, m.Exists(ctx, "LMS Course", "a"))
}

func TestOnUpdateSeesOld(t *testing.T) {
	m, ctx := setup(t)
	var old string
	m.Hooks.On("LMS Course", hooks.OnUpdate, func(hc *hooks.Ctx) error {
		if hc.Old != nil {
			old = hc.Old.Str("title")
		}
		return nil
	})
	c := actor.With(ctx, mod)
	_, err := m.Insert(c, course("a"))
	require.NoError(t, err)
	_, err = m.Update(c, "LMS Course", "a", document.Doc{"title": "B"})
	require.NoError(t, err)
	require.Equal(t, "a", old)
}

func TestStudentListsOwnEnrollments(t *testing.T) {
	m, ctx := setup(t)
	sc := actor.With(ctx, student)
	_, err := m.Insert(model.Sudo(actor.With(ctx, actor.Actor{User: "o@x.com", Roles: []string{"LMS Student"}})), document.Doc{"doctype": "LMS Enrollment", "course": "c", "member": "o@x.com"})
	require.NoError(t, err)
	_, err = m.Insert(sc, document.Doc{"doctype": "LMS Enrollment", "course": "c", "member": "s@x.com"})
	require.NoError(t, err)
	rows, err := m.List(sc, store.ListQuery{Doctype: "LMS Enrollment", Fields: []string{"name", "member"}})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "s@x.com", rows[0].Str("member"))
}

func TestStudentCannotAddRoleToOtherUser(t *testing.T) {
	m, ctx := setup(t)
	_, err := m.Insert(model.Sudo(actor.With(ctx, actor.System)), document.Doc{"doctype": "User", "name": "o@x.com", "email": "o@x.com", "first_name": "O"})
	require.NoError(t, err)
	_, err = m.Insert(actor.With(ctx, student), document.Doc{"doctype": "Has Role", "parent": "o@x.com", "parenttype": "User", "parentfield": "roles", "role": "Moderator"})
	require.True(t, compat.IsExc(err, "PermissionError"), "%v", err)
}
