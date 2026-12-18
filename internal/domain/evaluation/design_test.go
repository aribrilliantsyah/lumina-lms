package evaluation

import (
	"context"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"github.com/stretchr/testify/require"
)

func TestCertificateDesignValidation(t *testing.T) {
	for _, raw := range []string{`{"layout":"invalid"}`, `{"paper":"A3"}`, `{"accent":"red"}`, `{"background":"https://example.com/a.png"}`, `{"logo":"/files/a.svg"}`, `{bad}`} {
		_, err := parseCertificateDesign(raw)
		require.Error(t, err, raw)
	}
	d, err := parseCertificateDesign(`{"layout":"frame","paper":"A4 portrait","accent":"#123456","logo":"/files/logo.png"}`)
	require.NoError(t, err)
	require.Equal(t, "frame", d.Layout)
	require.Equal(t, "A4 portrait", d.Paper)
	d, err = parseCertificateDesign("")
	require.NoError(t, err)
	require.Equal(t, "classic", d.Layout)
}

func TestCertificateDesignTemplateRenders(t *testing.T) {
	body, err := templateFS.ReadFile("templates/certificate.html")
	require.NoError(t, err)
	tpl, err := pongo2.FromBytes(body)
	require.NoError(t, err)
	html, err := tpl.Execute(pongo2.Context{"doc": map[string]any{"design_json": "{}", "certificate_number": "CERT-2026-001"}, "design": certificateDesignContext(CertificateDesign{Layout: "frame", Accent: "#123456", Title: "Achievement"}, nil), "member": map[string]any{"full_name": "Learner"}, "course": map[string]any{"title": "Safety"}})
	require.NoError(t, err)
	require.Contains(t, html, "Achievement")
	require.Contains(t, html, "Learner")
	require.Contains(t, html, "Safety")
	require.Contains(t, html, "CERT-2026-001")
}

func TestCertificatePDFRenderer(t *testing.T) {
	if _, bin := findPDFTool(); bin == "" {
		t.Skip("PDF renderer not installed")
	}
	pdf, err := htmlToPDF(context.Background(), `<!DOCTYPE html><html><head><style>@page { size: A4 landscape; margin: 0; }</style></head><body>Achievement</body></html>`)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(pdf), "%PDF-"))
}

func TestCertificateDesignMultipleImages(t *testing.T) {
	raw := `{"layout":"frame","paper":"A4 landscape","accent":"#123456","logos":[{"url":"/files/one.png"},{"url":"/files/two.png"}],"signatures":[{"name":"Director","title":"CEO","image":"/files/sign.png"}]}`
	d, err := parseCertificateDesign(raw)
	require.NoError(t, err)
	context := certificateDesignContext(d, nil)
	require.Len(t, context["logos"], 2)
	require.Len(t, context["signatures"], 1)
	_, err = parseCertificateDesign(`{"layout":"frame","paper":"A4 landscape","accent":"#123456","signatures":[{"image":"https://evil.example/sign.png"}]}`)
	require.Error(t, err)
}

func TestFullDakCertificateDesignParsingAndRendering(t *testing.T) {
	raw := `{
		"isEnabled": true,
		"designType": "template",
		"paperSize": "f4_landscape",
		"templateKey": "editorial",
		"templateColor": "gold",
		"showContentPanel": true,
		"contentPanelOpacity": 0.85,
		"numberFormat": "CERT/{YEAR}/{EVENT}/{SEQ}",
		"issueDateSource": "fixed",
		"fixedIssueDate": "2026-08-17",
		"showQrCode": true,
		"qrScale": 1.2,
		"qrOffsetX": 88,
		"qrOffsetY": 82,
		"showInstitution": true,
		"organizationName": "Digital Amore Kriyanesia",
		"titleText": "Sertifikat Kompetensi",
		"bodyText": "Telah menyelesaikan pelatihan.",
		"footerText": "Terverifikasi resmi.",
		"signatureLayout": "left_right",
		"textStyles": {
			"recipientName": {
				"visible": true,
				"fontFamily": "serif",
				"fontWeight": "bold",
				"fontStyle": "italic",
				"underline": true,
				"fontSize": 40,
				"offsetY": -8,
				"color": "#0b1f3f",
				"outlineColor": "#ffffff",
				"outlineWidth": 1.5
			}
		},
		"logos": [
			{"id": "l1", "url": "/files/logo1.png", "scale": 1.1, "offsetX": 14, "offsetY": 14}
		],
		"signatures": [
			{"id": "s1", "signerName": "Direktur", "signerTitle": "CEO", "signatureUrl": "/files/ttd1.png", "signatureScale": 1.2},
			{"id": "s2", "signerName": "Instruktur", "signerTitle": "Lead", "signatureUrl": "/files/ttd2.png", "signatureScale": 1.0}
		]
	}`
	d, err := parseCertificateDesign(raw)
	require.NoError(t, err)
	require.Equal(t, "f4_landscape", d.PaperSize)
	require.Equal(t, "editorial", d.TemplateKey)
	require.Equal(t, "gold", d.TemplateColor)
	require.Equal(t, "left_right", d.SignatureLayout)
	require.Equal(t, "CERT/{YEAR}/{EVENT}/{SEQ}", d.NumberFormat)
	require.Equal(t, "fixed", d.IssueDateSource)
	require.Equal(t, "2026-08-17", d.FixedIssueDate)

	ctxMap := certificateDesignContext(d, nil)
	require.Equal(t, "330mm 210mm", ctxMap["paper"])
	require.Len(t, ctxMap["logos"], 1)
	require.Len(t, ctxMap["signatures"], 2)
	require.Equal(t, true, ctxMap["is_two_sig_split"])
	require.Equal(t, true, ctxMap["show_qr_code"])

	styles := ctxMap["styles"].(map[string]map[string]any)
	require.Contains(t, styles["recipientName"]["css"], "Times New Roman")
	require.Contains(t, styles["recipientName"]["css"], "40.00pt")
	require.Contains(t, styles["recipientName"]["css"], "text-decoration:underline")
	require.Contains(t, styles["recipientName"]["css"], "-webkit-text-stroke:3.00pt #ffffff")
	require.Equal(t, true, styles["institution"]["visible"])

	body, err := templateFS.ReadFile("templates/certificate.html")
	require.NoError(t, err)
	tpl, err := pongo2.FromBytes(body)
	require.NoError(t, err)
	html, err := tpl.Execute(pongo2.Context{
		"doc":               map[string]any{"certificate_number": "CERT/2026/DM/0001"},
		"has_custom_design": true,
		"design":            ctxMap,
		"member":            map[string]any{"full_name": "Budi"},
		"institution":       "PT Maju Jaya",
		"course":            map[string]any{"title": "Digital Marketing"},
		"event_name":        "Digital Marketing",
		"issue_date":        "17 Aug 2026",
		"qr_data_url":       "data:image/png;base64,AAAA",
	})
	require.NoError(t, err)
	require.Contains(t, html, "Sertifikat Kompetensi")
	require.Contains(t, html, "PT Maju Jaya")
	require.Contains(t, html, "data:image/png;base64,AAAA")
	require.Contains(t, html, "Direktur")
	require.Contains(t, html, "Instruktur")

	for _, bad := range []string{
		`{"templateColor":"purple"}`,
		`{"numberFormat":"CERT/../{SEQ}"}`,
		`{"signatureLayout":"invalid"}`,
		`{"issueDateSource":"tomorrow"}`,
		`{"fixedIssueDate":"17-08-2026"}`,
	} {
		_, err := parseCertificateDesign(bad)
		require.Error(t, err, bad)
	}
}
