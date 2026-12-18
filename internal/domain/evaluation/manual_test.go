package evaluation_test

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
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

func TestGeneratedCertificatePDFForAdminAndLearner(t *testing.T) {
	if _, err := exec.LookPath("chromium"); err != nil {
		t.Skip("Chromium is not on PATH for integration test")
	}
	env, course := certEnv(t)
	mod := env.Login(t, modr)
	var cert map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{"doc": map[string]any{
		"doctype": "LMS Certificate", "member": stud, "course": course, "issue_date": "2026-03-04", "published": 1,
		"design_json": `{"layout":"frame","paper":"A4 landscape","accent":"#123456","title":"Achievement"}`,
	}}, &cert)
	path := "/api/method/frappe.utils.print_format.download_pdf?doctype=LMS+Certificate&name=" + cert["name"].(string)
	adminResponse, adminPDF := mod.GetURL(path)
	require.Equal(t, http.StatusOK, adminResponse.StatusCode)
	require.Equal(t, "application/pdf", adminResponse.Header.Get("Content-Type"))
	require.True(t, bytes.HasPrefix(adminPDF, []byte("%PDF-")))
	learnerResponse, learnerPDF := env.Login(t, stud).GetURL(path)
	require.Equal(t, http.StatusOK, learnerResponse.StatusCode)
	require.True(t, bytes.HasPrefix(learnerPDF, []byte("%PDF-")))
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

func TestDefaultCertificateDesignSettingsAndNumberFormat(t *testing.T) {
	env, course := certEnv(t)
	mod := env.Login(t, modr)

	design := `{"isEnabled":true,"designType":"template","paperSize":"letter_landscape","templateKey":"split","templateColor":"green","numberFormat":"CERT/{YEAR}/{EVENT}/{SEQ}","showQrCode":true}`
	mod.Call(t, "frappe.client.set_value", map[string]any{
		"doctype":   "LMS Settings",
		"name":      "LMS Settings",
		"fieldname": map[string]any{"default_certificate_design": design},
	}, nil)

	var settings map[string]any
	mod.Call(t, "lms.lms.api.get_lms_settings", nil, &settings)
	require.Equal(t, design, settings["default_certificate_design"])

	// Issuing a certificate without per-cert design_json uses the default numberFormat.
	var cert map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{
		"doc": map[string]any{
			"doctype":    "LMS Certificate",
			"member":     stud,
			"course":     course,
			"issue_date": "2026-05-10",
		},
	}, &cert)
	require.Equal(t, "CERT/2026/G1/0001", cert["certificate_number"])

	// Invalid default_certificate_design on LMS Settings is rejected.
	mod.Fail(t, "frappe.client.set_value", map[string]any{
		"doctype":   "LMS Settings",
		"name":      "LMS Settings",
		"fieldname": map[string]any{"default_certificate_design": `{"templateKey":"nope"}`},
	}, "ValidationError")
}

func TestCertificateTemplateReusableInCourseAndBatch(t *testing.T) {
	env, course := certEnv(t)
	mod := env.Login(t, modr)

	// Create reusable template without selecting any member.
	var tplA map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{
		"doc": map[string]any{
			"doctype":     "LMS Certificate Template",
			"title":       "Template Pelatihan K3",
			"is_default":  1,
			"design_json": `{"isEnabled":true,"designType":"template","paperSize":"f4_landscape","templateKey":"editorial","templateColor":"gold","numberFormat":"K3/{YEAR}/{EVENT}/{SEQ}"}`,
		},
	}, &tplA)
	require.Equal(t, "Template Pelatihan K3", tplA["title"])
	require.Equal(t, float64(1), tplA["is_default"])

	// Creating a second default clears is_default on the first.
	var tplB map[string]any
	mod.Call(t, "frappe.client.insert", map[string]any{
		"doc": map[string]any{
			"doctype":     "LMS Certificate Template",
			"title":       "Template Batch Khusus",
			"is_default":  1,
			"design_json": `{"isEnabled":true,"designType":"template","paperSize":"a4_landscape","templateKey":"bold","templateColor":"navy","numberFormat":"BATCH/{YEAR}/{SEQ}"}`,
		},
	}, &tplB)
	var afterA map[string]any
	mod.Call(t, "frappe.client.get", map[string]any{"doctype": "LMS Certificate Template", "name": tplA["name"]}, &afterA)
	require.Equal(t, float64(0), afterA["is_default"])

	// Attach tplA specifically to the course; auto-issued completion cert inherits it.
	mod.Call(t, "frappe.client.set_value", map[string]any{
		"doctype":   "LMS Course",
		"name":      course,
		"fieldname": map[string]any{"certificate_template": tplA["name"]},
	}, nil)

	var cert map[string]any
	env.Login(t, stud).Call(t, "lms.lms.doctype.lms_certificate.lms_certificate.create_certificate", map[string]any{"course": course}, &cert)
	require.Equal(t, tplA["name"], cert["certificate_template"])
	require.Contains(t, cert["certificate_number"], "K3/")
}
