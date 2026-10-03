package community_test

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResetPasswordMailsALinkThatSetsThePassword(t *testing.T) {
	env := newEnv(t)
	g := env.Guest()
	env.User(t, "learner@x.com", "LMS Student")
	const done = "Password reset instructions have been sent to your email"

	// no outgoing mail at all: say so instead of pretending to send
	t.Setenv("LMS_SMTP_HOST", "")
	g.Fail(t, "frappe.core.doctype.user.user.reset_password", map[string]any{"user": "learner@x.com"}, "ValidationError")

	t.Setenv("LMS_SMTP_HOST", "smtp.invalid")
	var out string
	g.Call(t, "frappe.core.doctype.user.user.reset_password", map[string]any{"user": "LEARNER@x.com"}, &out)
	require.Equal(t, done, out)
	last := env.Mail.Sent[len(env.Mail.Sent)-1]
	require.Equal(t, []string{"learner@x.com"}, last.To)
	m := regexp.MustCompile(`/update-password\?key=([0-9a-f]+)`).FindStringSubmatch(last.HTML)
	require.Len(t, m, 2)

	// unknown accounts get the same answer and no mail
	n := len(env.Mail.Sent)
	g.Call(t, "frappe.core.doctype.user.user.reset_password", map[string]any{"user": "nobody@x.com"}, &out)
	require.Equal(t, done, out)
	g.Call(t, "frappe.core.doctype.user.user.reset_password", map[string]any{"user": "Administrator"}, &out)
	require.Equal(t, done, out)
	require.Len(t, env.Mail.Sent, n)

	resp, body := g.GetURL("/update-password?key=" + m[1])
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "new_password")
	resp, body = g.GetURL("/forgot-password")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "reset_password")

}
