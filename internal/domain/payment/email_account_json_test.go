package payment_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The Settings form posts a JSON body, so ports and checks arrive as JSON
// numbers, not strings. They must validate like their string forms do.
func TestCreateEmailAccountAcceptsNumbersInAJSONBody(t *testing.T) {
	env := newEnv(t)
	admin := env.Login(t, "Administrator")
	var name string
	admin.Call(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{
		"service": "Custom", "email_id": "lms@school.test", "email_account_name": "School", "password": "p",
		"enable_outgoing": 1, "default_outgoing": 1, "smtp_server": "smtp.school.test", "smtp_port": 2525,
		"use_ssl_for_outgoing": 0}}, &name)
	require.Equal(t, "School", name)
	require.Equal(t, "2525", env.Get(t, "Email Account", "School").Str("smtp_port"))
	var rows []map[string]any
	admin.Call(t, "lms.lms.email_account.get_email_accounts", map[string]any{"search": "", "start": 0}, &rows)
	require.Len(t, rows, 1)
}
