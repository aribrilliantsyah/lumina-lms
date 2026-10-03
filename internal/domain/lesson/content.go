package lesson

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
)

// macroRE is md.MACRO_RE: {{ Name("arg") }}.
var macroRE = regexp.MustCompile(`{{ *(\w+)\(([^{}]*)\) *}}`)

type macro struct{ Name, Arg string }

// findMacros ports md.find_macros.
func findMacros(text string) []macro {
	if text == "" {
		return nil
	}
	var out []macro
	for _, m := range macroRE.FindAllStringSubmatch(text, -1) {
		out = append(out, macro{m[1], strings.Trim(m[2], " '\"")})
	}
	return out
}

// editorjsBlocks ports utils.get_editorjs_blocks: blocks that are objects whose
// `data` (when present) is an object; [] for anything else.
func editorjsBlocks(content string) []map[string]any {
	var data any
	if content == "" || json.Unmarshal([]byte(content), &data) != nil {
		return nil
	}
	obj, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	blocks, ok := obj["blocks"].([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, b := range blocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if d, has := bm["data"]; has {
			if _, ok := d.(map[string]any); !ok {
				continue
			}
		}
		out = append(out, bm)
	}
	return out
}

func blockType(b map[string]any) string { s, _ := b["type"].(string); return s }

func blockData(b map[string]any) map[string]any {
	d, _ := b["data"].(map[string]any)
	if d == nil {
		return map[string]any{}
	}
	return d
}

func str(v any) string { s, _ := v.(string); return s }

// lessonIcon ports utils.get_lesson_icon.
func lessonIcon(body, content string) string {
	if content != "" {
		for _, b := range editorjsBlocks(content) {
			d := blockData(b)
			switch blockType(b) {
			case "upload":
				switch strings.ToLower(str(d["file_type"])) {
				case "mp4", "webm", "ogg", "mov":
					return "icon-youtube"
				}
			case "embed":
				switch str(d["service"]) {
				case "youtube", "vimeo", "cloudflareStream", "bunnyStream":
					return "icon-youtube"
				}
			case "quiz":
				return "icon-quiz"
			case "assignment":
				return "icon-assignment"
			case "program":
				return "icon-code"
			}
		}
		return "icon-list"
	}
	for _, m := range findMacros(body) {
		if m.Name == "YouTubeVideo" || m.Name == "Video" {
			return "icon-youtube"
		}
		if m.Name == "Quiz" {
			return "icon-quiz"
		}
	}
	return "icon-list"
}

// formControlTags mirrors html_sanitizer.FORM_CONTROL_TAGS (kept in sync with the
// rich profile of frontend/src/directives/safeHtmlLevels.ts).
var formControlTags = []string{"form", "input", "button", "textarea", "select", "option", "label", "fieldset"}

// htmlPolicy approximates frappe's sanitize_html allowlist.
var htmlPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowStyling()
	p.AllowAttrs("style").Globally()
	p.AllowAttrs("target").OnElements("a")
	return p
}()

func sanitizeHTML(s string) string { return htmlPolicy.Sanitize(s) }

// sanitizeJSON ports utils.sanitize_json.
func sanitizeJSON(node any) any {
	switch x := node.(type) {
	case map[string]any:
		for k, v := range x {
			x[k] = sanitizeJSON(v)
		}
		return x
	case []any:
		for i, v := range x {
			x[i] = sanitizeJSON(v)
		}
		return x
	case string:
		if strings.ContainsAny(x, "<>") {
			return sanitizeHTML(x)
		}
	}
	return node
}

// sanitizeEditorJS ports utils.sanitize_editorjs: non-JSON is returned untouched.
func sanitizeEditorJS(raw any) any {
	s, ok := raw.(string)
	if !ok {
		return raw
	}
	var data any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil || dec.More() {
		return raw
	}
	out, err := marshalNoEscape(sanitizeJSON(data))
	if err != nil {
		return raw
	}
	return out
}

func marshalNoEscape(v any) (string, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(sb.String(), "\n"), nil
}

// privateMediaRE / rewritePrivateMedia port utils.rewrite_private_media.
var privateMediaRE = regexp.MustCompile(`/private/files/([^"'\\]+)`)

const serveResourceEndpoint = "/api/method/lms.lms.doctype.course_lesson.course_lesson.serve_resource?file_url="

func rewritePrivateMedia(content any) any {
	s, ok := content.(string)
	if !ok || s == "" {
		return content
	}
	return privateMediaRE.ReplaceAllStringFunc(s, func(m string) string {
		return serveResourceEndpoint + pyQuote(m)
	})
}

// pyQuote is urllib.parse.quote with safe="/".
func pyQuote(s string) string {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-~/"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(hex2(c)))
		}
	}
	return b.String()
}

func hex2(c byte) string {
	const h = "0123456789abcdef"
	return string([]byte{h[c>>4], h[c&15]})
}
