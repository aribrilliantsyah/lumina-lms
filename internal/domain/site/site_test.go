package site_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/all"
	"lms/internal/domain/site"
	"lms/internal/helpdocs"
)

func newEnv(t *testing.T) *apptest.Env {
	return apptest.New(t, domain.Area{Name: "site", Register: site.Register, Mount: site.Mount})
}

var frappeRe = regexp.MustCompile(`(?i)frappe|erpnext`)

func TestRootOpensTheCourseList(t *testing.T) {
	env := apptest.New(t, all.Areas()...)
	g := env.Guest()
	for _, path := range []string{"/", "/catalog"} {
		resp, _ := g.GetURL(path)
		require.Equal(t, 302, resp.StatusCode, path)
		require.Equal(t, "/lms/courses", resp.Header.Get("Location"), path)
	}
	// Guests browse published courses in the app itself (guest access is on by default).
	_, err := env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Course", "title": "Go Basics",
		"short_introduction": "intro", "description": "<p>d</p>", "published": 1})
	require.NoError(t, err)
	_, err = env.P.Model.Insert(env.Ctx, document.Doc{"doctype": "LMS Course", "title": "Draft Only",
		"short_introduction": "intro", "description": "<p>d</p>", "published": 0})
	require.NoError(t, err)
	var settings map[string]any
	g.Call(t, "lms.lms.api.get_lms_settings", nil, &settings)
	require.EqualValues(t, 1, settings["allow_guest_access"])
	var list []map[string]any
	g.Call(t, "lms.lms.utils.get_courses", map[string]any{"filters": map[string]any{}, "limit_page_length": 50}, &list)
	var titles []string
	for _, c := range list {
		titles = append(titles, c["title"].(string))
	}
	require.Contains(t, titles, "Go Basics")
	require.NotContains(t, titles, "Draft Only")
	resp, body := g.GetURL("/lms/courses")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), `id="app"`)
	// A first-time visitor is told they are a guest, so the app shows the
	// course list instead of treating them as signed in and bouncing to /login.
	resp, _ = env.Guest().GetURL("/lms/courses")
	var userID string
	for _, ck := range resp.Cookies() {
		if ck.Name == "user_id" {
			userID = ck.Value
		}
	}
	require.Equal(t, "Guest", userID)
}

func TestHelpCenterSystemManagerSeesEveryArticleWithoutFrappeLinks(t *testing.T) {
	env := newEnv(t)
	env.User(t, "manager@example.com", "System Manager")
	c := env.Login(t, "manager@example.com")
	resp, body := c.GetURL("/docs")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "How can we help?")

	entries, err := fs.ReadDir(helpdocs.Content, "content")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, e := range entries {
		slug := strings.TrimSuffix(e.Name(), ".md")
		resp, body := c.GetURL("/docs/" + slug)
		require.Equal(t, 200, resp.StatusCode, slug)
		require.False(t, frappeRe.MatchString(string(body)), "article %s mentions Frappe", slug)
		for _, m := range docLinkRe.FindAllStringSubmatch(string(body), -1) {
			r, _ := c.GetURL("/docs/" + m[1])
			require.Equal(t, 200, r.StatusCode, "%s links to missing article %s", slug, m[1])
		}
	}
	resp, _ = c.GetURL("/docs/does-not-exist")
	require.Equal(t, 404, resp.StatusCode)
}

var docLinkRe = regexp.MustCompile(`href="/docs/([a-z0-9-]+)"`)

// Learner guides that must exist for learners and guests.
var learnerSlugs = []string{"learner-getting-started", "learner-taking-a-course", "learner-batches-and-live-classes",
	"learner-quizzes-and-assignments", "learner-certificates", "learner-account"}

func TestHelpCenterLearnerSeesOnlyLearnerGuides(t *testing.T) {
	env := newEnv(t)
	env.User(t, "learner@example.com", "LMS Student")
	for name, c := range map[string]*apptest.Client{"guest": env.Guest(), "learner": env.Login(t, "learner@example.com")} {
		for _, slug := range learnerSlugs {
			resp, _ := c.GetURL("/docs/" + slug)
			require.Equal(t, 200, resp.StatusCode, "%s %s", name, slug)
		}
		for _, slug := range []string{"create-a-course", "setting-up-email", "lumina-api", "introduction"} {
			resp, _ := c.GetURL("/docs/" + slug)
			require.Equal(t, 404, resp.StatusCode, "%s must not read %s", name, slug)
		}
		_, body := c.GetURL("/docs")
		require.NotContains(t, string(body), "Setting up email", name)
		require.NotContains(t, string(body), "Create a course", name)
		require.Contains(t, string(body), "Learner guides", name)
	}
}

func TestHelpCenterStaffSeesAuthoringNotAdministration(t *testing.T) {
	env := newEnv(t)
	env.User(t, "creator@example.com", "Course Creator")
	c := env.Login(t, "creator@example.com")
	for slug, want := range map[string]int{"create-a-course": 200, "learner-certificates": 200, "lumina-api": 404, "setting-up": 404, "roles": 404} {
		resp, _ := c.GetURL("/docs/" + slug)
		require.Equal(t, want, resp.StatusCode, slug)
	}
}

func TestHelpCenterSearchRespectsAudience(t *testing.T) {
	env := newEnv(t)
	_, body := env.Guest().GetURL("/docs?q=SMTP")
	require.NotContains(t, string(body), "/docs/setting-up-email")

	env.User(t, "manager@example.com", "System Manager")
	_, body = env.Login(t, "manager@example.com").GetURL("/docs?q=SMTP")
	require.Contains(t, string(body), "/docs/setting-up-email")
}

func TestHelpCenterNavigationRespectsAudience(t *testing.T) {
	env := newEnv(t)
	g := env.Guest()
	for _, slug := range learnerSlugs {
		_, body := g.GetURL("/docs/" + slug)
		for _, m := range docLinkRe.FindAllStringSubmatch(string(body), -1) {
			require.True(t, strings.HasPrefix(m[1], "learner-"), "%s links to %s", slug, m[1])
		}
	}
}

func TestHelpCenterResponsesArePrivate(t *testing.T) {
	env := newEnv(t)
	for _, path := range []string{"/docs", "/docs/learner-account", "/docs/does-not-exist"} {
		resp, _ := env.Guest().GetURL(path)
		require.Contains(t, resp.Header.Get("Cache-Control"), "private", path)
		require.Contains(t, resp.Header.Get("Vary"), "Cookie", path)
	}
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
