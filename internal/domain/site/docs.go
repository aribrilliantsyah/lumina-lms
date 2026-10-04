package site

import (
	"bytes"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"

	"lms/internal/helpdocs"
	"lms/internal/platform"
)

var ugc = bluemonday.UGCPolicy()

// sanitize renders admin-entered rich text safely.
func sanitize(s string) template.HTML { return template.HTML(ugc.Sanitize(s)) } //nolint:gosec // sanitized

// Article is one Help Center page.
type Article struct {
	Slug, Title, Section string
	Body                 template.HTML
	Summary              string
	Headings             []Heading
}

// Heading is an in-page anchor.
type Heading struct{ ID, Text string }

// Section groups articles in the sidebar, in a fixed order.
type Section struct {
	Title    string
	Articles []*Article
}

// sections is the Help Center outline. Articles not listed here still render
// at /docs/<slug> and appear under "More".
var sections = []struct {
	Title string
	Slugs []string
}{
	{"Getting started", []string{"introduction", "setting-up", "roles"}},
	{"Courses", []string{"create-a-course", "add-a-chapter", "add-a-lesson"}},
	{"Batches & programs", []string{"create-a-batch", "create-a-live-class", "add-a-program"}},
	{"Assessments", []string{"quizzes", "assignments", "programming-exercises"}},
	{"Certification", []string{"issue-a-certificate", "custom-certificate-templates"}},
	{"Administration", []string{"setting-up-email", "setting-up-payment-gateway", "participant-api"}},
}

var (
	docsOnce sync.Once
	docsBy   map[string]*Article
	docsNav  []Section
	docsErr  error
)

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

var (
	h2Re    = regexp.MustCompile(`<h2 id="([^"]+)">(.*?)</h2>`)
	tagRe   = regexp.MustCompile(`<[^>]+>`)
	titleRe = regexp.MustCompile(`(?m)^#\s+(.+)$`)
)

func loadDocs() {
	docsBy = map[string]*Article{}
	entries, err := fs.ReadDir(helpdocs.Content, "content")
	if err != nil {
		docsErr = err
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		raw, err := fs.ReadFile(helpdocs.Content, "content/"+e.Name())
		if err != nil {
			docsErr = err
			return
		}
		a := &Article{Slug: strings.TrimSuffix(e.Name(), ".md")}
		src := string(raw)
		if m := titleRe.FindStringSubmatchIndex(src); m != nil {
			a.Title = strings.TrimSpace(src[m[2]:m[3]])
			src = src[:m[0]] + src[m[1]:] // the page header shows the title
		} else {
			a.Title = strings.ReplaceAll(a.Slug, "-", " ")
		}
		var buf bytes.Buffer
		if err := md.Convert([]byte(src), &buf); err != nil {
			docsErr = err
			return
		}
		body := ugc.AllowAttrs("id").OnElements("h2", "h3").Sanitize(buf.String())
		for _, m := range h2Re.FindAllStringSubmatch(body, -1) {
			a.Headings = append(a.Headings, Heading{ID: m[1], Text: tagRe.ReplaceAllString(m[2], "")})
		}
		a.Body = template.HTML(body) //nolint:gosec // sanitized above
		a.Summary = summary(body)
		docsBy[a.Slug] = a
	}
	placed := map[string]bool{}
	for _, s := range sections {
		sec := Section{Title: s.Title}
		for _, slug := range s.Slugs {
			if a, ok := docsBy[slug]; ok {
				a.Section = s.Title
				sec.Articles = append(sec.Articles, a)
				placed[slug] = true
			}
		}
		if len(sec.Articles) > 0 {
			docsNav = append(docsNav, sec)
		}
	}
	var more []*Article
	for slug, a := range docsBy {
		if !placed[slug] {
			a.Section = "More"
			more = append(more, a)
		}
	}
	sort.Slice(more, func(i, j int) bool { return more[i].Title < more[j].Title })
	if len(more) > 0 {
		docsNav = append(docsNav, Section{Title: "More", Articles: more})
	}
}

func summary(body string) string {
	if i := strings.Index(body, "<p>"); i >= 0 {
		if j := strings.Index(body[i:], "</p>"); j > 0 {
			t := strings.TrimSpace(tagRe.ReplaceAllString(body[i+3:i+j], ""))
			if r := []rune(t); len(r) > 160 {
				t = strings.TrimSpace(string(r[:157])) + "…"
			}
			return t
		}
	}
	return ""
}

type docsData struct {
	Brand    Brand
	Nav      []Section
	Article  *Article
	Prev     *Article
	Next     *Article
	Query    string
	Results  []*Article
	Searched bool
}

func docsIndex(c *echo.Context, p *platform.Platform) error {
	docsOnce.Do(loadDocs)
	if docsErr != nil {
		return docsErr
	}
	ctx := model(c)
	d := docsData{Brand: brand(ctx, p), Nav: docsNav, Query: strings.TrimSpace(c.QueryParam("q"))}
	if d.Query != "" {
		d.Searched = true
		d.Results = searchDocs(d.Query)
	}
	return render(c, http.StatusOK, "docs_index.html", d)
}

func docsArticle(c *echo.Context, p *platform.Platform, slug string) error {
	docsOnce.Do(loadDocs)
	if docsErr != nil {
		return docsErr
	}
	ctx := model(c)
	a, ok := docsBy[slug]
	d := docsData{Brand: brand(ctx, p), Nav: docsNav, Article: a}
	if !ok {
		return render(c, http.StatusNotFound, "docs_index.html", docsData{Brand: d.Brand, Nav: docsNav, Searched: true, Query: slug})
	}
	var flat []*Article
	for _, s := range docsNav {
		flat = append(flat, s.Articles...)
	}
	for i, x := range flat {
		if x.Slug == slug {
			if i > 0 {
				d.Prev = flat[i-1]
			}
			if i+1 < len(flat) {
				d.Next = flat[i+1]
			}
		}
	}
	return render(c, http.StatusOK, "docs_article.html", d)
}

// searchDocs ranks title hits above body hits; every word must match.
func searchDocs(q string) []*Article {
	words := strings.Fields(strings.ToLower(q))
	type hit struct {
		a     *Article
		score int
	}
	var hits []hit
	for _, a := range docsBy {
		title := strings.ToLower(a.Title)
		text := strings.ToLower(tagRe.ReplaceAllString(string(a.Body), " "))
		score := 0
		for _, w := range words {
			switch {
			case strings.Contains(title, w):
				score += 10
			case strings.Contains(text, w):
				score++
			default:
				score = -1
			}
			if score < 0 {
				break
			}
		}
		if score > 0 {
			hits = append(hits, hit{a, score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].a.Title < hits[j].a.Title
	})
	out := make([]*Article, len(hits))
	for i, h := range hits {
		out[i] = h.a
	}
	return out
}
