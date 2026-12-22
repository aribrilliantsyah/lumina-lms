package evaluation

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	maxDesignJSONBytes  = 65536
	maxDesignLogos      = 12
	maxDesignSignatures = 3
)

var (
	hexColor       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	numberFormatRe = regexp.MustCompile(`^[A-Za-z0-9/._\-{} ()]+$`)
	fixedDateRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// CertificateDesign stores full certificate customization settings (compatible with
// both legacy short keys and full DAK-style editor keys).
type CertificateDesign struct {
	IsEnabled *bool `json:"isEnabled,omitempty"`

	DesignType    string `json:"designType,omitempty"`
	PaperSize     string `json:"paperSize,omitempty"`
	TemplateKey   string `json:"templateKey,omitempty"`
	TemplateColor string `json:"templateColor,omitempty"`

	// Legacy short fields kept for backward compatibility.
	Layout string `json:"layout,omitempty"`
	Paper  string `json:"paper,omitempty"`
	Accent string `json:"accent,omitempty"`

	BackgroundPath    string  `json:"backgroundPath,omitempty"`
	Background        string  `json:"background,omitempty"`
	BackgroundScale   float64 `json:"backgroundScale,omitempty"`
	BackgroundOffsetX float64 `json:"backgroundOffsetX,omitempty"`
	BackgroundOffsetY float64 `json:"backgroundOffsetY,omitempty"`

	ShowContentPanel    *bool    `json:"showContentPanel,omitempty"`
	ContentPanelOpacity *float64 `json:"contentPanelOpacity,omitempty"`

	NumberFormat    string `json:"numberFormat,omitempty"`
	IssueDateSource string `json:"issueDateSource,omitempty"`
	FixedIssueDate  string `json:"fixedIssueDate,omitempty"`

	ShowQrCode *bool   `json:"showQrCode,omitempty"`
	QrPosition string  `json:"qrPosition,omitempty"`
	QrScale    float64 `json:"qrScale,omitempty"`
	QrOffsetX  *float64 `json:"qrOffsetX,omitempty"`
	QrOffsetY  *float64 `json:"qrOffsetY,omitempty"`

	ShowInstitution bool `json:"showInstitution,omitempty"`

	OrganizationName string `json:"organizationName,omitempty"`
	TitleText        string `json:"titleText,omitempty"`
	BodyText         string `json:"bodyText,omitempty"`
	FooterText       string `json:"footerText,omitempty"`

	// Legacy text/media fields.
	Logo         string `json:"logo,omitempty"`
	Signature    string `json:"signature,omitempty"`
	Organization string `json:"organization,omitempty"`
	Title        string `json:"title,omitempty"`
	Body         string `json:"body,omitempty"`
	Footer       string `json:"footer,omitempty"`
	Signer       string `json:"signer,omitempty"`
	SignerTitle  string `json:"signerTitle,omitempty"`

	TextStyles      map[string]CertificateTextStyle `json:"textStyles,omitempty"`
	Logos           []CertificateImage              `json:"logos,omitempty"`
	Signatures      []CertificateSigner             `json:"signatures,omitempty"`
	SignatureLayout string                          `json:"signatureLayout,omitempty"`
}

type CertificateTextStyle struct {
	Visible      *bool    `json:"visible,omitempty"`
	FontFamily   string   `json:"fontFamily,omitempty"`
	FontWeight   string   `json:"fontWeight,omitempty"`
	FontStyle    string   `json:"fontStyle,omitempty"`
	Underline    bool     `json:"underline,omitempty"`
	FontSize     *float64 `json:"fontSize,omitempty"`
	OffsetY      *float64 `json:"offsetY,omitempty"`
	Color        *string  `json:"color,omitempty"`
	OutlineColor string   `json:"outlineColor,omitempty"`
	OutlineWidth *float64 `json:"outlineWidth,omitempty"`
}

type CertificateImage struct {
	ID       string   `json:"id,omitempty"`
	URL      string   `json:"url,omitempty"`
	Path     string   `json:"path,omitempty"`
	Position string   `json:"position,omitempty"`
	Scale    *float64 `json:"scale,omitempty"`
	OffsetX  *float64 `json:"offsetX,omitempty"`
	OffsetY  *float64 `json:"offsetY,omitempty"`
}

func (img CertificateImage) effectiveURL() string {
	if img.URL != "" {
		return img.URL
	}
	return img.Path
}

type CertificateSigner struct {
	ID             string   `json:"id,omitempty"`
	Name           string   `json:"name,omitempty"`
	Title          string   `json:"title,omitempty"`
	Image          string   `json:"image,omitempty"`
	SignerName     string   `json:"signerName,omitempty"`
	SignerTitle    string   `json:"signerTitle,omitempty"`
	SignatureURL   string   `json:"signatureUrl,omitempty"`
	SignaturePath  string   `json:"signaturePath,omitempty"`
	SignatureScale *float64 `json:"signatureScale,omitempty"`
}

func (s CertificateSigner) effectiveName() string {
	if s.SignerName != "" {
		return s.SignerName
	}
	return s.Name
}

func (s CertificateSigner) effectiveTitle() string {
	if s.SignerTitle != "" {
		return s.SignerTitle
	}
	return s.Title
}

func (s CertificateSigner) effectiveImage() string {
	if s.SignatureURL != "" {
		return s.SignatureURL
	}
	if s.SignaturePath != "" {
		return s.SignaturePath
	}
	return s.Image
}

type certificatePalette struct {
	Accent string
	Soft   string
	Wash   string
	Ink    string
}

var certificatePalettes = map[string]certificatePalette{
	"blue":   {Accent: "#1554cf", Soft: "#eef5ff", Wash: "#d9e8ff", Ink: "#0b1f3f"},
	"gold":   {Accent: "#b7791f", Soft: "#fff7ed", Wash: "#fdecc8", Ink: "#3f2a08"},
	"green":  {Accent: "#047857", Soft: "#ecfdf5", Wash: "#c8f6df", Ink: "#063b2d"},
	"navy":   {Accent: "#0f172a", Soft: "#eff6ff", Wash: "#cbd5e1", Ink: "#020617"},
	"maroon": {Accent: "#9f1239", Soft: "#fff1f2", Wash: "#fecdd3", Ink: "#4c0519"},
	"mono":   {Accent: "#27272a", Soft: "#f4f4f5", Wash: "#d4d4d8", Ink: "#18181b"},
}

type certificatePaperSpec struct {
	Key       string
	Label     string
	CSSSize   string
	WidthPt   float64
	HeightPt  float64
	WidthMM   string
	HeightMM  string
}

var certificatePaperSpecs = map[string]certificatePaperSpec{
	"a4_landscape":     {Key: "a4_landscape", Label: "A4 landscape", CSSSize: "A4 landscape", WidthPt: 842, HeightPt: 595, WidthMM: "297mm", HeightMM: "210mm"},
	"letter_landscape": {Key: "letter_landscape", Label: "Letter landscape", CSSSize: "Letter landscape", WidthPt: 792, HeightPt: 612, WidthMM: "279.4mm", HeightMM: "215.9mm"},
	"legal_landscape":  {Key: "legal_landscape", Label: "Legal landscape", CSSSize: "Legal landscape", WidthPt: 1008, HeightPt: 612, WidthMM: "355.6mm", HeightMM: "215.9mm"},
	"f4_landscape":     {Key: "f4_landscape", Label: "F4/Folio landscape", CSSSize: "330mm 210mm", WidthPt: 936, HeightPt: 595, WidthMM: "330mm", HeightMM: "210mm"},
	"a4_portrait":      {Key: "a4_portrait", Label: "A4 portrait", CSSSize: "A4 portrait", WidthPt: 595, HeightPt: 842, WidthMM: "210mm", HeightMM: "297mm"},
}

var legacyPaperToKey = map[string]string{
	"A4 landscape":     "a4_landscape",
	"A4 portrait":      "a4_portrait",
	"Letter landscape": "letter_landscape",
	"Legal landscape":  "legal_landscape",
	"F4 landscape":     "f4_landscape",
}

var legacyTemplateMap = map[string]string{
	"formal_blue":    "classic",
	"modern_gold":    "ribbon",
	"clean_green":    "frame",
	"executive_navy": "split",
	"soft_maroon":    "editorial",
	"mono_luxe":      "bold",
}

var legacyColorMap = map[string]string{
	"formal_blue":    "blue",
	"modern_gold":    "gold",
	"clean_green":    "green",
	"executive_navy": "navy",
	"soft_maroon":    "maroon",
	"mono_luxe":      "mono",
}

var validTemplates = map[string]bool{
	"classic":   true,
	"ribbon":    true,
	"frame":     true,
	"split":     true,
	"editorial": true,
	"bold":      true,
}

type normalizedTextStyle struct {
	Visible      bool
	FontFamily   string
	FontWeight   string
	FontStyle    string
	Underline    bool
	FontSize     float64
	OffsetY      float64
	Color        string
	OutlineColor string
	OutlineWidth float64
}

var defaultTextStyleOrder = []string{
	"organizationName", "titleText", "certificateNumber", "recipientLabel",
	"recipientName", "institution", "bodyText", "eventName",
	"dateLabel", "issueDate", "footerText", "signerName", "signerTitle",
}

func defaultTextStylesMap() map[string]normalizedTextStyle {
	return map[string]normalizedTextStyle{
		"organizationName":  {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 14, OutlineColor: "#ffffff"},
		"titleText":         {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 24, OutlineColor: "#ffffff"},
		"certificateNumber": {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 15, OutlineColor: "#ffffff"},
		"recipientLabel":    {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 16, OutlineColor: "#ffffff"},
		"recipientName":     {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 36, OutlineColor: "#ffffff"},
		"institution":       {Visible: false, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 18, OutlineColor: "#ffffff"},
		"bodyText":          {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 13, OutlineColor: "#ffffff"},
		"eventName":         {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 18, OutlineColor: "#ffffff"},
		"dateLabel":         {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 11, OutlineColor: "#ffffff"},
		"issueDate":         {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 12, OutlineColor: "#ffffff"},
		"footerText":        {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 10, OutlineColor: "#ffffff"},
		"signerName":        {Visible: true, FontFamily: "sans", FontWeight: "bold", FontStyle: "normal", FontSize: 12, OutlineColor: "#ffffff"},
		"signerTitle":       {Visible: true, FontFamily: "sans", FontWeight: "normal", FontStyle: "normal", FontSize: 13, OutlineColor: "#ffffff"},
	}
}

func parseCertificateDesign(raw string) (CertificateDesign, error) {
	d := CertificateDesign{
		DesignType:    "template",
		PaperSize:     "a4_landscape",
		TemplateKey:   "classic",
		TemplateColor: "blue",
		Layout:        "classic",
		Paper:         "A4 landscape",
		Accent:        "#1554cf",
	}
	if strings.TrimSpace(raw) == "" {
		return d, nil
	}
	if len(raw) > maxDesignJSONBytes {
		return d, compat.Validation("Certificate design is too large.")
	}
	var parsed CertificateDesign
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return d, compat.Validation("Invalid certificate design.")
	}

	if parsed.DesignType != "" && parsed.DesignType != "template" && parsed.DesignType != "background" {
		return d, compat.Validation("Invalid certificate design type.")
	}
	if parsed.DesignType != "" {
		d.DesignType = parsed.DesignType
	}

	// Layout / TemplateKey resolution (supports both legacy `layout` and DAK `templateKey`).
	rawTpl := parsed.TemplateKey
	if rawTpl == "" {
		rawTpl = parsed.Layout
	}
	if rawTpl != "" {
		if mapped, ok := legacyTemplateMap[rawTpl]; ok {
			if parsed.TemplateColor == "" {
				if c, okC := legacyColorMap[rawTpl]; okC {
					parsed.TemplateColor = c
				}
			}
			rawTpl = mapped
		}
		if !validTemplates[rawTpl] {
			return d, compat.Validation("Invalid certificate layout.")
		}
		d.TemplateKey = rawTpl
		d.Layout = rawTpl
	}

	// Paper size resolution (supports both legacy `paper` and DAK `paperSize`).
	if parsed.Paper != "" {
		key, ok := legacyPaperToKey[parsed.Paper]
		if !ok {
			return d, compat.Validation("Invalid certificate paper size.")
		}
		d.PaperSize = key
		d.Paper = parsed.Paper
	}
	if parsed.PaperSize != "" {
		spec, ok := certificatePaperSpecs[parsed.PaperSize]
		if !ok {
			return d, compat.Validation("Invalid certificate paper size.")
		}
		d.PaperSize = spec.Key
		d.Paper = spec.Label
	}

	// Color / Accent resolution.
	if parsed.TemplateColor != "" {
		pal, ok := certificatePalettes[parsed.TemplateColor]
		if !ok {
			return d, compat.Validation("Invalid certificate template color.")
		}
		d.TemplateColor = parsed.TemplateColor
		d.Accent = pal.Accent
	}
	if parsed.Accent != "" {
		if !hexColor.MatchString(parsed.Accent) {
			return d, compat.Validation("Invalid certificate accent color.")
		}
		d.Accent = strings.ToLower(parsed.Accent)
	}

	// Media paths validation.
	bg := firstNonEmptyStr(parsed.BackgroundPath, parsed.Background)
	if err := validateDesignImage(bg); err != nil {
		return d, err
	}
	d.BackgroundPath = bg
	d.Background = bg
	if parsed.DesignType == "" && bg != "" {
		d.DesignType = "background"
	}
	d.BackgroundScale = parsed.BackgroundScale
	d.BackgroundOffsetX = parsed.BackgroundOffsetX
	d.BackgroundOffsetY = parsed.BackgroundOffsetY

	for _, u := range []string{parsed.Logo, parsed.Signature} {
		if err := validateDesignImage(u); err != nil {
			return d, err
		}
	}
	d.Logo = parsed.Logo
	d.Signature = parsed.Signature

	if len(parsed.Logos) > maxDesignLogos {
		return d, compat.Validation("A certificate supports at most 12 logos.")
	}
	if len(parsed.Signatures) > maxDesignSignatures {
		return d, compat.Validation("A certificate supports at most 3 signatures.")
	}
	for _, logo := range parsed.Logos {
		if err := validateDesignImage(logo.effectiveURL()); err != nil {
			return d, err
		}
	}
	for _, signer := range parsed.Signatures {
		if err := validateDesignImage(signer.effectiveImage()); err != nil {
			return d, err
		}
		if len(signer.effectiveName()) > 200 || len(signer.effectiveTitle()) > 200 {
			return d, compat.Validation("Signer text is too long.")
		}
	}
	d.Logos = parsed.Logos
	d.Signatures = parsed.Signatures

	if parsed.SignatureLayout != "" && parsed.SignatureLayout != "default" && parsed.SignatureLayout != "left_center" && parsed.SignatureLayout != "left_right" {
		return d, compat.Validation("Invalid signature layout.")
	}
	d.SignatureLayout = parsed.SignatureLayout
	if d.SignatureLayout == "" {
		d.SignatureLayout = "default"
	}

	if parsed.NumberFormat != "" {
		if len(parsed.NumberFormat) > 120 || strings.Contains(parsed.NumberFormat, "..") || !numberFormatRe.MatchString(parsed.NumberFormat) {
			return d, compat.Validation("Invalid certificate number format.")
		}
		d.NumberFormat = parsed.NumberFormat
	}
	if parsed.IssueDateSource != "" && parsed.IssueDateSource != "event_end" && parsed.IssueDateSource != "today" && parsed.IssueDateSource != "fixed" {
		return d, compat.Validation("Invalid certificate issue date source.")
	}
	d.IssueDateSource = parsed.IssueDateSource
	if d.IssueDateSource == "" {
		d.IssueDateSource = "event_end"
	}
	if parsed.FixedIssueDate != "" {
		if !fixedDateRe.MatchString(parsed.FixedIssueDate) {
			return d, compat.Validation("Invalid fixed issue date.")
		}
		d.FixedIssueDate = parsed.FixedIssueDate
	}

	d.IsEnabled = parsed.IsEnabled
	d.ShowContentPanel = parsed.ShowContentPanel
	d.ContentPanelOpacity = parsed.ContentPanelOpacity
	d.ShowQrCode = parsed.ShowQrCode
	d.QrPosition = parsed.QrPosition
	d.QrScale = parsed.QrScale
	d.QrOffsetX = parsed.QrOffsetX
	d.QrOffsetY = parsed.QrOffsetY
	d.ShowInstitution = parsed.ShowInstitution

	d.OrganizationName = firstNonEmptyStr(parsed.OrganizationName, parsed.Organization)
	d.Organization = d.OrganizationName
	d.TitleText = firstNonEmptyStr(parsed.TitleText, parsed.Title)
	d.Title = d.TitleText
	d.BodyText = firstNonEmptyStr(parsed.BodyText, parsed.Body)
	d.Body = d.BodyText
	d.FooterText = firstNonEmptyStr(parsed.FooterText, parsed.Footer)
	d.Footer = d.FooterText
	d.Signer = parsed.Signer
	d.SignerTitle = parsed.SignerTitle
	d.TextStyles = parsed.TextStyles

	for _, text := range []string{d.OrganizationName, d.TitleText, d.FooterText, d.Signer, d.SignerTitle} {
		if len(text) > 500 {
			return d, compat.Validation("Certificate text is too long.")
		}
	}
	if len(d.BodyText) > 1500 {
		return d, compat.Validation("Certificate body text is too long.")
	}
	for _, ts := range d.TextStyles {
		if ts.Color != nil && *ts.Color != "" && !hexColor.MatchString(*ts.Color) {
			return d, compat.Validation("Invalid text style color.")
		}
		if ts.OutlineColor != "" && !hexColor.MatchString(ts.OutlineColor) {
			return d, compat.Validation("Invalid text outline color.")
		}
	}
	return d, nil
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func validateDesignImage(u string) error {
	lower := strings.ToLower(strings.SplitN(u, "?", 2)[0])
	if u != "" && ((!strings.HasPrefix(u, "/files/") && !strings.HasPrefix(u, "/private/files/")) || !(strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".webp"))) {
		return compat.Validation("Certificate images must be uploaded PNG, JPG or WebP files.")
	}
	return nil
}

func (d CertificateDesign) enabled() bool {
	if d.IsEnabled == nil {
		return true
	}
	return *d.IsEnabled
}

func (d CertificateDesign) paperSpec() certificatePaperSpec {
	if spec, ok := certificatePaperSpecs[d.PaperSize]; ok {
		return spec
	}
	return certificatePaperSpecs["a4_landscape"]
}

func (d CertificateDesign) palette() certificatePalette {
	if pal, ok := certificatePalettes[d.TemplateColor]; ok {
		if d.Accent != "" && hexColor.MatchString(d.Accent) && d.TemplateColor == "" {
			pal.Accent = d.Accent
		}
		return pal
	}
	pal := certificatePalettes["blue"]
	if d.Accent != "" && hexColor.MatchString(d.Accent) {
		pal.Accent = d.Accent
	}
	return pal
}

func clampFloat(v, min, max float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return min
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func normalizeStyles(d CertificateDesign) map[string]normalizedTextStyle {
	out := defaultTextStylesMap()
	for _, key := range defaultTextStyleOrder {
		def := out[key]
		raw, exists := d.TextStyles[key]
		if !exists {
			if key == "institution" && d.ShowInstitution {
				def.Visible = true
				out[key] = def
			}
			continue
		}
		if raw.Visible != nil {
			def.Visible = *raw.Visible
		} else if key == "institution" {
			def.Visible = d.ShowInstitution
		}
		if raw.FontFamily == "sans" || raw.FontFamily == "serif" || raw.FontFamily == "mono" {
			def.FontFamily = raw.FontFamily
		}
		if raw.FontWeight == "normal" || raw.FontWeight == "bold" {
			def.FontWeight = raw.FontWeight
		}
		if raw.FontStyle == "normal" || raw.FontStyle == "italic" {
			def.FontStyle = raw.FontStyle
		}
		def.Underline = raw.Underline
		if raw.FontSize != nil {
			def.FontSize = clampFloat(*raw.FontSize, 8, 72)
		}
		if raw.OffsetY != nil {
			def.OffsetY = math.Round(clampFloat(*raw.OffsetY, -120, 120))
		}
		if raw.Color != nil && hexColor.MatchString(*raw.Color) {
			def.Color = strings.ToLower(*raw.Color)
		}
		if hexColor.MatchString(raw.OutlineColor) {
			def.OutlineColor = strings.ToLower(raw.OutlineColor)
		}
		if raw.OutlineWidth != nil {
			def.OutlineWidth = clampFloat(*raw.OutlineWidth, 0, 6)
		}
		out[key] = def
	}
	return out
}

func fontCSSFamily(key string) string {
	switch key {
	case "serif":
		return "Times New Roman, Times, Georgia, serif"
	case "mono":
		return "Courier New, Courier, monospace"
	default:
		return "Helvetica Neue, Helvetica, Arial, Plus Jakarta Sans, sans-serif"
	}
}

func defaultColorForTextKey(key string, pal certificatePalette, showPanel, darkNoPanel bool) string {
	if key == "organizationName" {
		if showPanel {
			return pal.Accent
		}
		if darkNoPanel {
			return "#cbd5e1"
		}
		return "#64748b"
	}
	switch key {
	case "titleText", "recipientName", "eventName", "issueDate", "signerName":
		if darkNoPanel {
			return "#ffffff"
		}
		return "#020617"
	case "institution":
		if darkNoPanel {
			return "#e2e8f0"
		}
		return "#1e293b"
	case "bodyText", "dateLabel":
		if darkNoPanel {
			return "#e2e8f0"
		}
		return "#475569"
	default:
		if darkNoPanel {
			return "#cbd5e1"
		}
		return "#64748b"
	}
}

func buildTextCSS(key string, st normalizedTextStyle, fallbackColor string) string {
	lineHeights := map[string]string{
		"titleText":   "1.12",
		"bodyText":    "1.22",
		"eventName":   "1.15",
		"footerText":  "1.28",
		"signerName":  "1.28",
		"signerTitle": "1.28",
	}
	lh := lineHeights[key]
	if lh == "" {
		lh = "1"
	}
	color := st.Color
	if color == "" {
		color = fallbackColor
	}
	parts := []string{
		fmt.Sprintf("font-family:%s", fontCSSFamily(st.FontFamily)),
		fmt.Sprintf("font-weight:%s", map[bool]string{true: "700", false: "400"}[st.FontWeight == "bold"]),
		fmt.Sprintf("font-style:%s", map[bool]string{true: "italic", false: "normal"}[st.FontStyle == "italic"]),
		fmt.Sprintf("font-size:%.2fpt", st.FontSize),
		fmt.Sprintf("color:%s", color),
		fmt.Sprintf("line-height:%s", lh),
	}
	if key == "organizationName" {
		parts = append(parts, "letter-spacing:0.18em")
	}
	if st.Underline {
		parts = append(parts, "text-decoration:underline", "text-underline-offset:0.15em")
	}
	if st.OffsetY != 0 {
		parts = append(parts, "position:relative", fmt.Sprintf("top:%.2fpt", st.OffsetY))
	}
	if st.OutlineWidth > 0 {
		parts = append(parts, fmt.Sprintf("-webkit-text-stroke:%.2fpt %s", st.OutlineWidth*2, st.OutlineColor), "paint-order:stroke fill")
	}
	return strings.Join(parts, ";")
}

func certificateDesignContext(ctx context.Context, d CertificateDesign, f *files.Files) map[string]any {
	paper := d.paperSpec()
	pal := d.palette()
	tplKey := d.TemplateKey
	if tplKey == "" {
		tplKey = "classic"
	}
	designType := d.DesignType
	if designType == "" {
		designType = "template"
	}

	showPanel := true
	if d.ShowContentPanel != nil {
		showPanel = *d.ShowContentPanel
	}
	panelOpacity := 0.75
	if d.ContentPanelOpacity != nil {
		panelOpacity = clampFloat(*d.ContentPanelOpacity, 0, 1)
	}
	darkNoPanel := !showPanel && d.TemplateColor == "navy"

	bgURL := firstNonEmptyStr(d.BackgroundPath, d.Background)
	bgLocal := localAsset(ctx, f, bgURL)
	bgScale := d.BackgroundScale
	if bgScale <= 0 {
		bgScale = 1
	} else {
		bgScale = clampFloat(bgScale, 0.5, 2.0)
	}
	bgOffsetX := clampFloat(d.BackgroundOffsetX, -50, 50)
	bgOffsetY := clampFloat(d.BackgroundOffsetY, -50, 50)
	bgTransform := fmt.Sprintf("transform:translate(%.2f%%,%.2f%%) scale(%.2f);transform-origin:center;", bgOffsetX, bgOffsetY, bgScale)

	sheetStyle := fmt.Sprintf("background:linear-gradient(135deg,%s,#fff 48%%,%s);", pal.Soft, pal.Wash)
	if designType == "background" && bgLocal != "" {
		sheetStyle = "background:#f1f5f9;"
	} else if tplKey == "split" {
		sheetStyle = fmt.Sprintf("background:linear-gradient(90deg,%s 0 31%%,%s 31%% 100%%);", pal.Accent, pal.Soft)
	} else if tplKey == "editorial" {
		sheetStyle = fmt.Sprintf("background:linear-gradient(180deg,#fff 0 62%%,%s 62%% 100%%);", pal.Soft)
	}

	contentPanelStyle := "padding:4.4%;border-radius:12pt;"
	if showPanel {
		contentPanelStyle += fmt.Sprintf("background:rgba(255,255,255,%.2f);border:1pt solid rgba(255,255,255,0.7);", panelOpacity)
	}

	contentAlign := "align-items:center;text-align:center;"
	if designType == "template" && tplKey == "editorial" {
		contentAlign = "align-items:flex-start;text-align:left;"
	} else if designType == "template" && tplKey == "split" {
		contentAlign = "align-items:stretch;text-align:left;"
	}

	stylesNorm := normalizeStyles(d)
	stylesOut := make(map[string]map[string]any, len(defaultTextStyleOrder))
	for _, key := range defaultTextStyleOrder {
		st := stylesNorm[key]
		fallback := defaultColorForTextKey(key, pal, showPanel, darkNoPanel)
		stylesOut[key] = map[string]any{
			"visible": st.Visible,
			"css":     buildTextCSS(key, st, fallback),
		}
	}

	// Logos (support multi-logo and legacy single logo).
	logos := make([]map[string]any, 0, len(d.Logos)+1)
	logoSources := d.Logos
	if len(logoSources) == 0 && d.Logo != "" {
		logoSources = []CertificateImage{{ID: "primary", URL: d.Logo, Position: "free"}}
	}
	for _, logo := range logoSources {
		rawURL := logo.effectiveURL()
		if rawURL == "" {
			continue
		}
		scale := 1.0
		if logo.Scale != nil {
			scale = clampFloat(*logo.Scale, 0.3, 3.0)
		}
		ox := 86.0
		if logo.OffsetX != nil {
			ox = clampFloat(*logo.OffsetX, 0, 100)
		}
		oy := 12.0
		if logo.OffsetY != nil {
			oy = clampFloat(*logo.OffsetY, 0, 100)
		}
		style := fmt.Sprintf("left:%.2f%%;top:%.2f%%;max-width:96pt;max-height:48pt;width:auto;height:auto;transform:translate(-50%%,-50%%) scale(%.2f);transform-origin:center;", ox, oy, scale)
		logos = append(logos, map[string]any{
			"url":   localAsset(ctx, f, rawURL),
			"style": style,
		})
	}

	// Signatures (support multi-signature and legacy single signer).
	sigSources := d.Signatures
	if len(sigSources) == 0 && (d.Signature != "" || d.Signer != "" || d.SignerTitle != "") {
		sigSources = []CertificateSigner{{
			ID:           "primary",
			SignerName:   d.Signer,
			SignerTitle:  d.SignerTitle,
			SignatureURL: d.Signature,
		}}
	}
	sigLayout := d.SignatureLayout
	if sigLayout != "left_center" && sigLayout != "left_right" {
		sigLayout = "default"
	}
	signatures := make([]map[string]any, 0, len(sigSources))
	for i, sig := range sigSources {
		scale := 1.0
		if sig.SignatureScale != nil {
			scale = clampFloat(*sig.SignatureScale, 0.3, 3.0)
		}
		imgURL := localAsset(ctx, f, sig.effectiveImage())
		order := ""
		if len(sigSources) == 2 && sigLayout == "left_right" {
			if i == 0 {
				order = "order:1;"
			} else {
				order = "order:3;"
			}
		} else if len(sigSources) == 2 && sigLayout == "left_center" {
			if i == 0 {
				order = "order:1;"
			} else {
				order = "order:2;"
			}
		}
		signatures = append(signatures, map[string]any{
			"name":        sig.effectiveName(),
			"title":       sig.effectiveTitle(),
			"image":       imgURL,
			"img_style":   fmt.Sprintf("max-height:%.2fpt;max-width:min(100%%,%.2fpt);width:auto;height:auto;margin-bottom:8pt;", 52*scale, 150*scale),
			"order_style": order,
		})
	}

	hasLeftFooter := stylesNorm["dateLabel"].Visible || stylesNorm["issueDate"].Visible || stylesNorm["footerText"].Visible
	isTwoSigSplit := len(signatures) == 2 && (sigLayout == "left_center" || sigLayout == "left_right")
	footerGridStyle := "grid-template-columns:minmax(0,1fr);"
	leftFooterOrder := "order:1;text-align:left;"
	if isTwoSigSplit {
		footerGridStyle = "grid-template-columns:repeat(3,minmax(0,1fr));"
		if sigLayout == "left_right" {
			leftFooterOrder = "order:2;text-align:center;"
		} else {
			leftFooterOrder = "order:3;text-align:left;"
		}
	} else if len(signatures) >= 3 {
		footerGridStyle = "grid-template-columns:minmax(0,1fr);"
	} else if len(signatures) == 2 {
		if hasLeftFooter {
			footerGridStyle = "grid-template-columns:minmax(0,0.75fr) minmax(0,1.25fr);"
		} else {
			footerGridStyle = "grid-template-columns:minmax(0,1fr);"
		}
	} else if len(signatures) == 1 {
		footerGridStyle = "grid-template-columns:repeat(2,minmax(0,1fr));"
	}

	showQR := true
	if d.ShowQrCode != nil {
		showQR = *d.ShowQrCode
	}
	qrScale := 1.0
	if d.QrScale > 0 {
		qrScale = clampFloat(d.QrScale, 0.5, 2.0)
	}
	qrX := 86.0
	if d.QrOffsetX != nil {
		qrX = clampFloat(*d.QrOffsetX, 0, 100)
	}
	qrY := 84.0
	if d.QrOffsetY != nil {
		qrY = clampFloat(*d.QrOffsetY, 0, 100)
	}
	qrStyle := fmt.Sprintf("left:%.2f%%;top:%.2f%%;width:56pt;height:56pt;transform:translate(-50%%,-50%%) scale(%.2f);transform-origin:center;", qrX, qrY, qrScale)

	lineColor := "#334155"
	if darkNoPanel {
		lineColor = "#94a3b8"
	}

	return map[string]any{
		"design_type":          designType,
		"layout":               tplKey,
		"template_key":         tplKey,
		"template_color":       d.TemplateColor,
		"paper":                paper.CSSSize,
		"paper_width":          paper.WidthMM,
		"paper_height":         paper.HeightMM,
		"accent":               pal.Accent,
		"soft":                 pal.Soft,
		"wash":                 pal.Wash,
		"sheet_style":          sheetStyle,
		"content_panel_style":  contentPanelStyle,
		"content_align_style":  contentAlign,
		"background":           bgLocal,
		"background_transform": bgTransform,
		"design_logo":          localAsset(ctx, f, d.Logo),
		"signature":            localAsset(ctx, f, d.Signature),
		"organization":         firstNonEmptyStr(d.OrganizationName, d.Organization),
		"title":                firstNonEmptyStr(d.TitleText, d.Title),
		"body":                 firstNonEmptyStr(d.BodyText, d.Body),
		"footer":               firstNonEmptyStr(d.FooterText, d.Footer),
		"signer":               d.Signer,
		"signer_title":         d.SignerTitle,
		"logos":                logos,
		"signatures":           signatures,
		"signature_count":      len(signatures),
		"signature_layout":     sigLayout,
		"is_two_sig_split":     isTwoSigSplit,
		"has_left_footer":      hasLeftFooter,
		"footer_grid_style":    footerGridStyle,
		"left_footer_order":    leftFooterOrder,
		"footer_gap":           fmt.Sprintf("%.2fpt", paper.WidthPt*0.018),
		"sig_gap":              fmt.Sprintf("%.2fpt", paper.WidthPt*0.0135),
		"line_color":           lineColor,
		"show_qr_code":         showQR,
		"qr_style":             qrStyle,
		"show_institution":     stylesNorm["institution"].Visible,
		"styles":               stylesOut,
		"issue_date_source":    d.IssueDateSource,
		"fixed_issue_date":     d.FixedIssueDate,
		"number_format":        d.NumberFormat,
	}
}

func validateCertificateDesign(doc document.Doc) error {
	_, err := parseCertificateDesign(doc.Str("design_json"))
	return err
}

func registerCertificateDesignHooks(p *platform.Platform) {
	p.Hooks.On("LMS Settings", hooks.Validate, func(hc *hooks.Ctx) error {
		raw := hc.Doc.Str("default_certificate_design")
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		_, err := parseCertificateDesign(raw)
		return err
	})
	p.Hooks.On("LMS Certificate Template", hooks.Validate, func(hc *hooks.Ctx) error {
		if strings.TrimSpace(hc.Doc.Str("title")) == "" {
			return compat.Validation("Certificate template title is required.")
		}
		raw := strings.TrimSpace(hc.Doc.Str("design_json"))
		if raw == "" {
			return compat.Validation("Certificate design is required.")
		}
		_, err := parseCertificateDesign(raw)
		return err
	})
	clearOtherDefaults := func(hc *hooks.Ctx) error {
		if !hc.Doc.Bool("is_default") {
			return nil
		}
		var q store.DB = p.Model.DB(hc.Ctx)
		if hc.Tx != nil {
			q = hc.Tx
		}
		_, err := q.Exec(hc.Ctx, `UPDATE lms_certificate_template SET is_default = 0 WHERE name <> $1 AND is_default = 1`, hc.Doc.Name())
		return err
	}
	p.Hooks.On("LMS Certificate Template", hooks.AfterInsert, clearOtherDefaults)
	p.Hooks.On("LMS Certificate Template", hooks.OnUpdate, clearOtherDefaults)
}

func resolveCertificateDesignRaw(ctx context.Context, p *platform.Platform, q store.DB, d document.Doc) (string, bool) {
	if raw := strings.TrimSpace(d.Str("design_json")); raw != "" {
		return raw, false
	}
	if q == nil && p != nil && p.Pool != nil {
		q = p.Model.DB(ctx)
	}
	if q == nil || p == nil {
		return "", false
	}

	lookupTemplate := func(tplName string) (string, bool) {
		tplName = strings.TrimSpace(tplName)
		if tplName == "" {
			return "", false
		}
		v, err := p.Store.Value(ctx, q, "LMS Certificate Template", tplName, "design_json")
		if err != nil {
			return "", false
		}
		if raw := strings.TrimSpace(document.ToString(v)); raw != "" {
			return raw, true
		}
		return "", false
	}

	if raw, ok := lookupTemplate(d.Str("certificate_template")); ok {
		return raw, true
	}
	if c := strings.TrimSpace(d.Str("course")); c != "" {
		if v, err := p.Store.Value(ctx, q, "LMS Course", c, "certificate_template"); err == nil {
			if raw, ok := lookupTemplate(document.ToString(v)); ok {
				return raw, true
			}
		}
	}
	if b := strings.TrimSpace(d.Str("batch_name")); b != "" {
		if v, err := p.Store.Value(ctx, q, "LMS Batch", b, "certificate_template"); err == nil {
			if raw, ok := lookupTemplate(document.ToString(v)); ok {
				return raw, true
			}
		}
	}
	var defRaw string
	if err := q.QueryRow(ctx, `SELECT coalesce(design_json, '') FROM lms_certificate_template WHERE is_default = 1 ORDER BY modified DESC LIMIT 1`).Scan(&defRaw); err == nil {
		if strings.TrimSpace(defRaw) != "" {
			return strings.TrimSpace(defRaw), true
		}
	}
	if rawDef, _ := p.Store.SingleValue(ctx, q, "LMS Settings", "default_certificate_design"); strings.TrimSpace(document.ToString(rawDef)) != "" {
		return strings.TrimSpace(document.ToString(rawDef)), true
	}
	return "", false
}

// formatFloatTrim formats a float without trailing zeros when unused.
func formatFloatTrim(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
