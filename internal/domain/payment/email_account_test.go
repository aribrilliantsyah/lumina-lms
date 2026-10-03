package payment_test

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
)

var accountReadFields = []string{"name", "email_account_name", "email_id", "service", "frappe_mail_site",
	"enable_incoming", "enable_outgoing", "default_incoming", "default_outgoing", "email_server", "incoming_port",
	"smtp_server", "smtp_port", "use_imap", "use_ssl", "use_ssl_for_outgoing", "login_id", "login_id_is_different"}

func emailCalls(account string) map[string]map[string]any {
	return map[string]map[string]any{
		"lms.lms.email_account.create_email_account":      {"data": map[string]any{"service": "GMail", "email_id": "x@y.com", "email_account_name": "X", "password": "p"}},
		"lms.lms.email_account.set_default_email_account": {"email_account": account, "kind": "outgoing"},
		"lms.lms.email_account.get_email_accounts":        {},
		"lms.lms.email_account.get_email_account":         {"name": account},
		"lms.lms.email_account.update_email_account":      {"name": account, "data": map[string]any{"enable_outgoing": 1}},
		"lms.lms.email_account.rename_email_account":      {"name": account, "new_name": "Renamed"},
		"lms.lms.email_account.delete_email_account":      {"name": account},
	}
}

// Port of lms/tests/security/test_email_account_permissions.py.
func TestEmailAccountPermissions(t *testing.T) {
	env := newEnv(t)
	student := env.User(t, "student@x.com", "LMS Student")
	moderator := env.User(t, "mod@x.com", "Moderator")
	admin := env.Login(t, "Administrator")
	var account string
	admin.Call(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{
		"service": "GMail", "email_id": "support@acme.com", "email_account_name": "Support", "password": "secret", "enable_outgoing": 1}}, &account)
	require.Equal(t, "Support", account)

	studentCl := env.Login(t, student)
	for _, cl := range []*apptest.Client{env.Guest(), studentCl} {
		for method, args := range emailCalls(account) {
			r := cl.Post(method, args)
			require.Contains(t, []int{401, 403}, r.Status, method)
		}
	}
	require.True(t, env.Exists("Email Account", account))
	require.False(t, env.Exists("Email Account", "Renamed"))
	require.False(t, env.Exists("Email Account", "X"))

	// the role check runs before input validation
	studentCl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": "not an object"}, "PermissionError")
	studentCl.Fail(t, "lms.lms.email_account.get_email_accounts", map[string]any{"start": "abc"}, "PermissionError")

	// a moderator who is not a system manager may read, and never sees a credential
	modCl := env.Login(t, moderator)
	var rows []map[string]any
	modCl.Call(t, "lms.lms.email_account.get_email_accounts", map[string]any{"search": "supp"}, &rows)
	require.Len(t, rows, 1)
	require.Equal(t, account, rows[0]["name"])
	keys := func(m map[string]any) []string {
		out := []string{}
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	want := append([]string{}, accountReadFields...)
	sort.Strings(want)
	require.Equal(t, want, keys(rows[0]))
	var row map[string]any
	modCl.Call(t, "lms.lms.email_account.get_email_account", map[string]any{"name": account}, &row)
	require.Equal(t, want, keys(row))
	require.Equal(t, "smtp.gmail.com", row["smtp_server"])
}

// Port of lms/lms/test_email_account.py.
func TestEmailAccountEndpoints(t *testing.T) {
	env := newEnv(t)
	cl := env.Login(t, "Administrator")
	create := func(data map[string]any) string {
		var name string
		cl.Call(t, "lms.lms.email_account.create_email_account", map[string]any{"data": data}, &name)
		return name
	}

	t.Run("input validation", func(t *testing.T) {
		cl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{"service": 5}}, "ValidationError")
		cl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{"service": "Pigeon"}}, "ValidationError")
		cl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{"service": "GMail", "password": 5}}, "ValidationError")
		for _, port := range []any{"abc", 0, 70000, true, "-1"} {
			cl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{"service": "Custom", "email_id": "a@b.com", "smtp_port": port}}, "ValidationError")
		}
	})

	t.Run("presets, custom server and login id", func(t *testing.T) {
		create(map[string]any{"service": "Sendgrid", "email_id": "sg@acme.com", "email_account_name": "SG", "password": "p"})
		sg := env.Get(t, "Email Account", "SG")
		require.Equal(t, "smtp.sendgrid.net", sg["smtp_server"])
		require.Equal(t, "Sendgrid", sg["service"])
		require.EqualValues(t, 1, sg["use_tls"])

		create(map[string]any{"service": "Custom", "email_id": "c@acme.com", "email_account_name": "Custom1", "password": "p",
			"email_server": "imap.acme.com", "incoming_port": "993", "smtp_server": "smtp.acme.com", "smtp_port": "465",
			"use_ssl": 1, "use_ssl_for_outgoing": 1, "login": "relay-login", "enable_incoming": 1})
		c := env.Get(t, "Email Account", "Custom1")
		require.Equal(t, "", c.Str("service"))
		require.Equal(t, "993", c.Str("incoming_port"))
		require.Equal(t, "465", c.Str("smtp_port"))
		require.EqualValues(t, 1, c["use_ssl_for_outgoing"])
		require.EqualValues(t, 0, c["use_tls"])
		require.Equal(t, "relay-login", c["login_id"])
		require.EqualValues(t, 1, c["login_id_is_different"])
		require.Len(t, c.Children("imap_folder"), 1)

		create(map[string]any{"service": "Custom", "email_id": "d@acme.com", "email_account_name": "Custom2", "smtp_server": "smtp.acme.com"})
		d := env.Get(t, "Email Account", "Custom2")
		require.Equal(t, "587", d.Str("smtp_port"))
		require.EqualValues(t, 1, d["use_tls"])
		require.Len(t, d.Children("imap_folder"), 0)

		create(map[string]any{"service": "Frappe Mail", "email_id": "fm@acme.com", "email_account_name": "FM",
			"api_key": "key-123", "api_secret": "secret-456", "frappe_mail_site": "https://frappemail.com"})
		fm := env.Get(t, "Email Account", "FM")
		require.Equal(t, "key-123", fm["api_key"])
		require.Equal(t, "https://frappemail.com", fm["frappe_mail_site"])

		cl.Fail(t, "lms.lms.email_account.create_email_account", map[string]any{"data": map[string]any{"service": "GMail", "email_id": "x@acme.com", "email_account_name": "SG"}}, "ValidationError")
	})

	t.Run("set default", func(t *testing.T) {
		cl.Fail(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": "SG", "kind": "sideways"}, "ValidationError")
		cl.Fail(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": 5, "kind": "outgoing"}, "ValidationError")
		cl.Fail(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": "Nope", "kind": "outgoing"}, "DoesNotExistError")
		cl.Fail(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": "SG", "kind": "outgoing"}, "ValidationError")

		create(map[string]any{"service": "GMail", "email_id": "a@acme.com", "email_account_name": "A", "enable_outgoing": 1, "default_outgoing": 1})
		create(map[string]any{"service": "GMail", "email_id": "b@acme.com", "email_account_name": "Support", "enable_outgoing": 1})
		var out map[string]any
		cl.Call(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": "Support", "kind": "outgoing"}, &out)
		require.Equal(t, map[string]any{"email_account": "Support", "kind": "outgoing"}, out)
		require.EqualValues(t, 0, env.Get(t, "Email Account", "A")["default_outgoing"])
		require.EqualValues(t, 1, env.Get(t, "Email Account", "Support")["default_outgoing"])

		cl.Call(t, "lms.lms.email_account.set_default_email_account", map[string]any{"email_account": "", "kind": "outgoing"}, &out)
		require.EqualValues(t, 0, env.Get(t, "Email Account", "Support")["default_outgoing"])
	})

	t.Run("update, rename, delete", func(t *testing.T) {
		cl.Fail(t, "lms.lms.email_account.update_email_account", map[string]any{"name": "SG", "data": map[string]any{"owner": "x"}}, "ValidationError")
		cl.Fail(t, "lms.lms.email_account.update_email_account", map[string]any{"name": "SG", "data": map[string]any{"use_ssl": 2}}, "ValidationError")
		var row map[string]any
		cl.Call(t, "lms.lms.email_account.update_email_account", map[string]any{"name": "SG", "data": map[string]any{
			"smtp_server": "smtp2.sendgrid.net", "use_ssl": "1", "password": ""}}, &row)
		require.Equal(t, "smtp2.sendgrid.net", row["smtp_server"])
		require.EqualValues(t, 1, row["use_ssl"])
		require.Equal(t, "p", env.Get(t, "Email Account", "SG")["password"], "a blank credential leaves the stored one")

		var name string
		cl.Call(t, "lms.lms.email_account.rename_email_account", map[string]any{"name": "SG", "new_name": " Grid "}, &name)
		require.Equal(t, "Grid", name)
		require.True(t, env.Exists("Email Account", "Grid"))
		require.False(t, env.Exists("Email Account", "SG"))

		cl.Call(t, "lms.lms.email_account.delete_email_account", map[string]any{"name": "Grid"}, &name)
		require.False(t, env.Exists("Email Account", "Grid"))

		var rows []map[string]any
		cl.Call(t, "lms.lms.email_account.get_email_accounts", map[string]any{"start": "0"}, &rows)
		require.NotEmpty(t, rows)
		for _, r := range rows {
			require.NotContains(t, r["email_id"], "example")
		}
	})
}
