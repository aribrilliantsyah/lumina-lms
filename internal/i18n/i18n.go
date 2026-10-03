// Package i18n reads the LMS .po catalogues.
package i18n

import (
	"bufio"
	"embed"
	"strconv"
	"strings"
	"sync"
)

//go:embed locale/*.po
var locales embed.FS

var (
	mu    sync.Mutex
	cache = map[string]map[string]string{}
)

// Translations returns msgid→msgstr (non-empty only) for lang ("id", "pt-BR"...).
func Translations(lang string) map[string]string {
	lang = strings.TrimSpace(lang)
	if lang == "" || lang == "en" {
		return map[string]string{}
	}
	mu.Lock()
	defer mu.Unlock()
	if m, ok := cache[lang]; ok {
		return m
	}
	m := load(lang)
	if len(m) == 0 && strings.ContainsAny(lang, "-_") {
		m = load(strings.FieldsFunc(lang, func(r rune) bool { return r == '-' || r == '_' })[0])
	}
	cache[lang] = m
	return m
}

func load(lang string) map[string]string {
	out := map[string]string{}
	for _, cand := range []string{lang, strings.ReplaceAll(lang, "-", "_")} {
		f, err := locales.Open("locale/" + cand + ".po")
		if err != nil {
			continue
		}
		defer f.Close()
		parse(bufio.NewScanner(f), out)
		break
	}
	return out
}

func unq(s string) string {
	v, err := strconv.Unquote(s)
	if err != nil {
		return strings.Trim(s, `"`)
	}
	return v
}

func parse(sc *bufio.Scanner, out map[string]string) {
	sc.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	var id, str, ctx strings.Builder
	state := ""
	flush := func() {
		if id.Len() > 0 && str.Len() > 0 {
			k := id.String()
			if ctx.Len() > 0 {
				k = k + ":" + ctx.String()
			}
			out[k] = str.String()
		}
		id.Reset()
		str.Reset()
		ctx.Reset()
		state = ""
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
			if state == "str" {
				flush()
			}
		case strings.HasPrefix(line, "msgctxt "):
			if state == "str" {
				flush()
			}
			ctx.WriteString(unq(strings.TrimPrefix(line, "msgctxt ")))
			state = "ctx"
		case strings.HasPrefix(line, "msgid "):
			if state == "str" {
				flush()
			}
			id.WriteString(unq(strings.TrimPrefix(line, "msgid ")))
			state = "id"
		case strings.HasPrefix(line, "msgstr "):
			str.WriteString(unq(strings.TrimPrefix(line, "msgstr ")))
			state = "str"
		case strings.HasPrefix(line, `"`):
			switch state {
			case "id":
				id.WriteString(unq(line))
			case "str":
				str.WriteString(unq(line))
			case "ctx":
				ctx.WriteString(unq(line))
			}
		}
	}
	flush()
}
