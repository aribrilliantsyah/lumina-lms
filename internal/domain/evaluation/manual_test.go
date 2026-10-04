package evaluation_test

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var autoNumber = regexp.MustCompile(`^CERT-\d{4}-\d{5}$`)

func TestManualCertificateNumbers(t *testing.T) {
	env, course := certEnv(t)
	mod := env.Login(t, modr)

	// Generated, number left empty: one is assigned, template defaults.
	var a map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": stud, "course": course, "issue_date": "2026-03-04"}}, &a)
	require.Regexp(t, autoNumber, a["certificate_number"])
	require.True(t, strings.HasPrefix(a["certificate_number"].(string), "CERT-2026-"))
	require.Equal(t, "Generated", a["source"])
	require.Equal(t, "Certificate", a["template"])

	// Saving again keeps the number.
	var after map[string]any
	mod.Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Certificate", "name": a["name"],
		"fieldname": "grade", "value": "A"}, &after)
	require.Equal(t, a["certificate_number"], after["certificate_number"])

	// A manual number is kept; a duplicate (any case) is refused.
	var b map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": other, "certificate_title": "First Aid (offline)",
		"certificate_number": "LMN/2026/007", "source": "Uploaded", "certificate_file": "/files/first-aid.pdf"}}, &b)
	require.Equal(t, "LMN/2026/007", b["certificate_number"])
	mod.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": stud, "certificate_title": "Other",
		"certificate_number": "lmn/2026/007", "source": "Uploaded", "certificate_file": "/files/x.pdf"}}, "ValidationError")

	// Bad numbers and an Uploaded certificate without a PDF are refused.
	mod.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": other, "certificate_title": "X", "certificate_number": "bad number!",
		"source": "Uploaded", "certificate_file": "/files/x.pdf"}}, "ValidationError")
	mod.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": other, "certificate_title": "X", "source": "Uploaded"}}, "ValidationError")
	mod.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": other, "certificate_title": "X", "source": "Uploaded",
		"certificate_file": "/files/x.png"}}, "ValidationError")

	// Generated certificates still need a completed enrollment.
	mod.Fail(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": other, "course": course}}, "ValidationError")
}

func TestUploadedCertificatePDFIsServed(t *testing.T) {
	env, _ := certEnv(t)
	mod := env.Login(t, modr)
	dir := filepath.Join(env.App.Files.Dir, "public", "files")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	pdf := []byte("%PDF-1.4\n% uploaded\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cert-up.pdf"), pdf, 0o644))

	var c map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": stud, "certificate_title": "Safety", "source": "Uploaded",
		"certificate_file": "/files/cert-up.pdf", "certificate_number": "UP-1", "published": 1}}, &c)

	res, body := mod.GetURL("/api/method/frappe.utils.print_format.download_pdf?doctype=LMS+Certificate&name=" + c["name"].(string))
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.Equal(t, "application/pdf", res.Header.Get("Content-Type"))
	require.Contains(t, res.Header.Get("Content-Disposition"), "UP-1.pdf")
	require.Equal(t, pdf, body)

	// The owner of a published certificate can read it too.
	res, _ = env.Login(t, stud).GetURL("/api/method/frappe.utils.print_format.download_pdf?doctype=LMS+Certificate&name=" + c["name"].(string))
	require.Equal(t, http.StatusOK, res.StatusCode)
}
