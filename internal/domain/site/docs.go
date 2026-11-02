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

	"lms/internal/actor"
	"lms/internal/domain/common"
	"lms/internal/helpdocs"
	"lms/internal/platform"
)

var ugc = bluemonday.UGCPolicy()

// sanitize renders admin-entered rich text safely.
func sanitize(s string) template.HTML { return template.HTML(ugc.Sanitize(s)) } //nolint:gosec // sanitized

// Article is one Help Center page.
type Article struct {
	Slug, Title, Section string
	Audience             Audience
	Body                 template.HTML
	Summary              string
	Headings             []Heading
}

// Audience is the least privileged reader allowed to see an article.
// Levels are ordered: a reader sees every article at or below their level.
type Audience int

const (
	AudienceLearner Audience = iota // guests and learners
	AudienceStaff                   // course creators, moderators, evaluators
	AudienceAdmin                   // System Manager / Administrator
)

// viewerAudience maps the request actor to the highest audience they may read.
func viewerAudience(a actor.Actor) Audience {
	switch {
	case a.IsSystemManager():
		return AudienceAdmin
	case common.IsStaff(a):
		return AudienceStaff
	default:
		return AudienceLearner
	}
}

// Heading is an in-page anchor.
type Heading struct{ ID, Text string }

// Section groups articles in the sidebar, in a fixed order.
type Section struct {
	Title    string
	Articles []*Article
}

// sections is the Help Center outline and decides who may read each article.
// Articles missing from the outline are treated as admin-only (fail closed).
var sections = []struct {
	Title    string
	Audience Audience
	Slugs    []string
}{
	{"Learner guides", AudienceLearner, []string{"learner-getting-started", "learner-taking-a-course",
		"learner-batches-and-live-classes", "learner-quizzes-and-assignments", "learner-certificates", "learner-account"}},
	{"Getting started", AudienceStaff, []string{"introduction"}},
	{"Courses", AudienceStaff, []string{"create-a-course", "add-a-chapter", "add-a-lesson"}},
	{"Batches & programs", AudienceStaff, []string{"create-a-batch", "create-a-live-class", "add-a-program"}},
	{"Assessments", AudienceStaff, []string{"quizzes", "assignments", "programming-exercises"}},
	{"Certification", AudienceStaff, []string{"issue-a-certificate"}},
	{"Administration", AudienceAdmin, []string{"setting-up", "roles", "custom-certificate-templates",
		"setting-up-email", "setting-up-payment-gateway", "lumina-api"}},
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
				a.Audience = s.Audience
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
			a.Audience = AudienceAdmin
			more = append(more, a)
		}
	}
	sort.Slice(more, func(i, j int) bool { return more[i].Title < more[j].Title })
	if len(more) > 0 {
		docsNav = append(docsNav, Section{Title: "More", Articles: more})
	}
}

// navFor returns the outline restricted to articles the reader may see.
func navFor(aud Audience) []Section {
	var out []Section
	for _, s := range docsNav {
		var arts []*Article
		for _, a := range s.Articles {
			if a.Audience <= aud {
				arts = append(arts, a)
			}
		}
		if len(arts) > 0 {
			out = append(out, Section{Title: s.Title, Articles: arts})
		}
	}
	return out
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
	aud := viewerAudience(actor.From(ctx))
	d := docsData{Brand: brand(ctx, p), Nav: navFor(aud), Query: strings.TrimSpace(c.QueryParam("q"))}
	if d.Query != "" {
		d.Searched = true
		d.Results = searchDocs(d.Query, aud)
	}
	return renderDocs(c, http.StatusOK, "docs_index.html", d)
}

func docsArticle(c *echo.Context, p *platform.Platform, slug string) error {
	docsOnce.Do(loadDocs)
	if docsErr != nil {
		return docsErr
	}
	ctx := model(c)
	aud := viewerAudience(actor.From(ctx))
	nav := navFor(aud)
	a, ok := docsBy[slug]
	d := docsData{Brand: brand(ctx, p), Nav: nav, Article: a}
	// Articles above the reader's level look exactly like missing ones.
	if !ok || a.Audience > aud {
		return renderDocs(c, http.StatusNotFound, "docs_index.html", docsData{Brand: d.Brand, Nav: nav, Searched: true, Query: slug})
	}
	var flat []*Article
	for _, s := range nav {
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
	return renderDocs(c, http.StatusOK, "docs_article.html", d)
}

// renderDocs renders a Help Center page. Content depends on the reader's roles,
// so shared caches must not reuse it across users.
func renderDocs(c *echo.Context, status int, name string, data any) error {
	var sb strings.Builder
	if err := templates().ExecuteTemplate(&sb, name, data); err != nil {
		return err
	}
	h := c.Response().Header()
	h.Set("Cache-Control", "private, no-cache")
	h.Add("Vary", "Cookie")
	return c.HTML(status, sb.String())
}

// searchDocs ranks title hits above body hits; every word must match.
// Only articles visible to aud are considered.
func searchDocs(q string, aud Audience) []*Article {
	words := strings.Fields(strings.ToLower(q))
	type hit struct {
		a     *Article
		score int
	}
	var hits []hit
	for _, a := range docsBy {
		if a.Audience > aud {
			continue
		}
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
