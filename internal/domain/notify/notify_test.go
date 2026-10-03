package notify_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/domain/notify"
	"lms/internal/store"
)

func TestNotify(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "n@x.com", "LMS Student")
	p := env.P
	ctx := actor.With(env.Ctx, actor.Actor{User: "Guest"})

	err := notify.Notify(ctx, p, notify.Notification{
		ForUser: "n@x.com", FromUser: "Administrator", Subject: "<b>Hello</b>",
		EmailContent: "<p>Body</p>", DocumentType: "User", DocumentName: "n@x.com", Link: "/lms", Email: true,
	})
	require.NoError(t, err)
	require.NoError(t, notify.Notify(ctx, p, notify.Notification{ForUser: "Guest", Subject: "x"}))

	rows, err := p.Store.List(env.Ctx, p.Model.DB(env.Ctx), store.ListQuery{Doctype: "Notification Log", Fields: []string{"*"},
		Filters: store.Eq(map[string]any{"for_user": "n@x.com"})})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	r := rows[0]
	require.Equal(t, "Administrator", r.Str("from_user"))
	require.Equal(t, "Alert", r.Str("type"))
	require.Equal(t, "/lms", r.Str("link"))
	require.Equal(t, "User", r.Str("document_type"))
	require.EqualValues(t, 0, r["read"])

	require.Len(t, env.Mail.Sent, 1)
	require.Equal(t, []string{"n@x.com"}, env.Mail.Sent[0].To)
	require.Equal(t, "Hello", env.Mail.Sent[0].Subject)
}
