package site_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/site"
	"lms/internal/helpdocs"
)

func newEnv(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "site", Register: site.Register, Mount: site.Mount})
}

func course(t *testing.T, env *apptest.Env, title string, published, featured, paid int, price float64) {
	env.Insert(t, document.Doc{"doctype": "LMS Course", "title": title, "short_introduction": title + " intro",
		"description": "<p>d</p>", "published": published, "featured": featured, "paid_course": paid,
		"course_price": price, "currency": "USD"})
}

var frappeRe = regexp.MustCompile(`(?i)frappe|erpnext`)

func TestHomepageListsOnlyPublishedCoursesAndIsBranded(t *testing.T) {
	env := newEnv(t)
	course(t, env, "Go Basics", 1, 1, 0, 0)
	course(t, env, "Advanced SQL", 1, 0, 1, 49)
	course(t, env, "Secret Draft", 0, 0, 0, 0)

	g := env.Guest()
	resp, body := g.GetURL("/")
	require.Equal(t, 200, resp.StatusCode)
	html := string(body)
	require.Contains(t, html, "Go Basics")
	require.Contains(t, html, "Advanced SQL")
	require.Contains(t, html, "$49")
	require.NotContains(t, html, "Secret Draft")
	require.Contains(t, html, "<title>Lumina")
	require.Contains(t, html, `href="/lms/courses/`)
	require.False(t, frappeRe.MatchString(html), "homepage must not mention Frappe")

	// Brand name follows Website Settings.
	_, err := env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "Website Settings", "Website Settings", document.Doc{"app_name": "Akademi Kita"})
	require.NoError(t, err)
	_, body = g.GetURL("/")
	require.Contains(t, string(body), "Akademi Kita")
}

func TestHomepageCanBeTurnedOff(t *testing.T) {
	env := newEnv(t)
	_, err := env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "LMS Settings", "LMS Settings", document.Doc{"enable_homepage": 0})
	require.NoError(t, err)
	resp, _ := env.Guest().GetURL("/")
	require.Equal(t, 302, resp.StatusCode)
	require.Equal(t, "/lms", resp.Header.Get("Location"))
}

func TestCatalogFiltersAndSearches(t *testing.T) {
	env := newEnv(t)
	course(t, env, "Go Basics", 1, 0, 0, 0)
	course(t, env, "Advanced SQL", 1, 0, 0, 0)
	g := env.Guest()
	_, body := g.GetURL("/catalog?q=sql")
	require.Contains(t, string(body), "Advanced SQL")
	require.NotContains(t, string(body), "Go Basics")
	require.Contains(t, string(body), "1 course")
	_, body = g.GetURL("/catalog?q=%3Cscript%3E")
	require.NotContains(t, string(body), "<script>", "search echo must be escaped")
}

func TestHelpCenterRendersEveryArticleWithoutFrappeLinks(t *testing.T) {
	env := newEnv(t)
	g := env.Guest()
	resp, body := g.GetURL("/docs")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "How can we help?")

	entries, err := fs.ReadDir(helpdocs.Content, "content")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, e := range entries {
		slug := strings.TrimSuffix(e.Name(), ".md")
		resp, body := g.GetURL("/docs/" + slug)
		require.Equal(t, 200, resp.StatusCode, slug)
		require.False(t, frappeRe.MatchString(string(body)), "article %s mentions Frappe", slug)
		for _, m := range regexp.MustCompile(`href="/docs/([a-z0-9-]+)"`).FindAllStringSubmatch(string(body), -1) {
			r, _ := g.GetURL("/docs/" + m[1])
			require.Equal(t, 200, r.StatusCode, "%s links to missing article %s", slug, m[1])
		}
	}
	resp, _ = g.GetURL("/docs/does-not-exist")
	require.Equal(t, 404, resp.StatusCode)
}

func TestVerifyShowsOnlyPublishedCertificates(t *testing.T) {
	env := newEnv(t)
	env.User(t, "lulus@example.com", "LMS Student")
	ins := func(num string, published int, expiry any) {
		_, err := env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Certificate", "member": "lulus@example.com",
			"certificate_title": "K3 Umum", "certificate_number": num, "source": "Uploaded",
			"certificate_file": "/files/k3.pdf", "issue_date": "2026-01-05", "expiry_date": expiry, "published": published})
		require.NoError(t, err)
	}
	ins("K3-2026-001", 1, nil)
	ins("K3-2026-002", 0, nil)
	ins("K3-2020-001", 1, "2021-01-01")
	ins("K3/2026/009", 1, nil)

	g := env.Guest()
	resp, body := g.GetURL("/verify")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "Verify a certificate")

	_, body = g.GetURL("/verify?number=k3-2026-001")
	require.Contains(t, string(body), "Valid certificate")
	require.Contains(t, string(body), "K3 Umum")
	require.Contains(t, string(body), "Jan 5, 2026")

	_, body = g.GetURL("/verify/K3%2F2026%2F009")
	require.Contains(t, string(body), "Valid certificate", "an escaped slash in the path must still verify")

	_, body = g.GetURL("/verify/K3-2020-001")
	require.Contains(t, string(body), "expired")

	_, body = g.GetURL("/verify?number=K3-2026-002")
	require.Contains(t, string(body), "No published certificate")
	require.NotContains(t, string(body), "K3 Umum")
	require.False(t, frappeRe.MatchString(string(body)))
}
