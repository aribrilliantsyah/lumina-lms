package client_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
)

// Regression: the SPA sends get_value with filters as a JSON object in the
// query string (GET). That must resolve like Frappe, including null values.
func TestGetValueQueryStringFilters(t *testing.T) {
	env := apptest.New(t)
	env.User(t, "m@x.com", "Moderator")
	cl := env.Login(t, "m@x.com")
	r := cl.GetMethod("frappe.client.get_value", map[string]string{
		"doctype": "LMS Category", "fieldname": "name", "filters": `{"name":"x"}`,
	})
	require.Equal(t, 200, r.Status, string(r.Body))
	r = cl.GetMethod("frappe.client.get_value", map[string]string{
		"doctype": "File", "fieldname": "file_size", "filters": `{"file_url":null}`,
	})
	require.Equal(t, 200, r.Status, string(r.Body))
}
