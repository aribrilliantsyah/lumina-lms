package assessment

import (
	"regexp"

	"github.com/microcosm-cc/bluemonday"
)

// richPolicy approximates frappe's sanitize_html allowlist: user content HTML
// with scripts, handlers and form controls removed (form controls are unwrapped
// to their text, like nh3 does).
var richPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class", "style").Globally()
	p.AllowElements("span", "div", "u", "s", "mark", "figure", "figcaption")
	return p
}()

var hasTagRE = regexp.MustCompile(`<[a-zA-Z!/][^>]*>`)

// sanitizeHTML is frappe sanitize_html(always_sanitize=True).
func sanitizeHTML(s string) string { return richPolicy.Sanitize(s) }

// sanitizeRichText is html_sanitizer.sanitize_rich_text: values without markup
// pass through untouched.
func sanitizeRichText(v any) any {
	s, ok := v.(string)
	if !ok || !hasTagRE.MatchString(s) {
		return v
	}
	return sanitizeHTML(s)
}
