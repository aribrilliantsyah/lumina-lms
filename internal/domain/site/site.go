// Package site serves the few public, server-rendered pages next to the app:
// the Help Center (/docs) and certificate verification (/verify). The site
// root opens the course list in the app itself; marketing/landing pages live
// outside Lumina.
package site

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/domain/common"
	"lms/internal/domain/evaluation"
	"lms/internal/files"
	"lms/internal/platform"
)

//go:embed templates/*.html
var templatesFS embed.FS

// DefaultAppName is shown until the site sets its own Brand Name.
const DefaultAppName = "Lumina"

var (
	tplOnce sync.Once
	tpl     *template.Template
)

func templates() *template.Template {
	tplOnce.Do(func() {
		tpl = template.Must(template.New("").Funcs(template.FuncMap{
			"year": func() int { return time.Now().Year() },
			"initial": func(s string) string {
				for _, r := range strings.TrimSpace(s) {
					return strings.ToUpper(string(r))
				}
				return "·"
			},
		}).ParseFS(templatesFS, "templates/*.html"))
	})
	return tpl
}

// Register adds no whitelisted methods; the site is pages only.
func Register(*platform.Platform, *files.Files) error { return nil }

// Mount adds the public routes.
func Mount(p *platform.Platform, e *echo.Echo, _ *files.Files) {
	// Lumina is the course app: the root and the old catalog URL open the
	// course list, which guests can browse when guest access is on.
	courses := func(c *echo.Context) error { return c.Redirect(http.StatusFound, common.LMSRoute(p, "courses")) }
	e.GET("/", courses)
	e.GET("/catalog", courses)
	e.GET("/docs", func(c *echo.Context) error { return docsIndex(c, p) })
	e.GET("/docs/:slug", func(c *echo.Context) error { return docsArticle(c, p, c.Param("slug")) })
	e.GET("/docs/", func(c *echo.Context) error { return c.Redirect(http.StatusMovedPermanently, "/docs") })
	e.GET("/verify", func(c *echo.Context) error { return verify(c, p, c.QueryParam("number")) })
	e.GET("/verify/:number", func(c *echo.Context) error {
		// Numbers may contain "/"; an escaped one (%2F) arrives still encoded.
		n, err := url.PathUnescape(c.Param("number"))
		if err != nil {
			n = c.Param("number")
		}
		return verify(c, p, n)
	})
}

type verifyData struct {
	Brand  Brand
	Number string
	Result *evaluation.Verification
}

// verify is the public certificate check: a number in, published facts out.
func verify(c *echo.Context, p *platform.Platform, number string) error {
	ctx := model(c)
	d := verifyData{Brand: brand(ctx, p), Number: strings.TrimSpace(number)}
	if d.Number != "" {
		res, err := evaluation.VerifyCertificate(ctx, p, d.Number)
		if err != nil {
			return err
		}
		d.Result = res
	}
	return render(c, http.StatusOK, "verify.html", d)
}

// Brand is what every public page shows in its header and footer.
type Brand struct {
	Name, Logo, Favicon, LMSPath string
	ContactEmail, ContactURL     string
	LoggedIn, SignupDisabled     bool
}

func brand(ctx context.Context, p *platform.Platform) Brand {
	q := p.Model.DB(ctx)
	ws, _ := p.Store.GetSingle(ctx, q, "Website Settings")
	ls, _ := p.Store.GetSingle(ctx, q, "LMS Settings")
	b := Brand{
		Name:           ws.Str("app_name"),
		Logo:           firstNonEmpty(ws.Str("banner_image"), ws.Str("app_logo")),
		Favicon:        firstNonEmpty(ws.Str("favicon"), "/assets/lms/frontend/favicon.png"),
		LMSPath:        common.LMSRoute(p, ""),
		ContactEmail:   ls.Str("contact_us_email"),
		ContactURL:     safeHref(ls.Str("contact_us_url")),
		LoggedIn:       !actor.From(ctx).IsGuest(),
		SignupDisabled: p.Cfg.SignupDisabled || ws.Bool("disable_signup") || ls.Bool("disable_signup"),
	}
	if b.Name == "" {
		b.Name = DefaultAppName
	}
	return b
}

func render(c *echo.Context, status int, name string, data any) error {
	var sb strings.Builder
	if err := templates().ExecuteTemplate(&sb, name, data); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.HTML(status, sb.String())
}

// ---- helpers ----

// model returns the request context.
func model(c *echo.Context) context.Context { return common.Ctx(c) }

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// safeHref allows only http(s) and mailto links and site-relative paths.
func safeHref(u string) string {
	u = strings.TrimSpace(u)
	l := strings.ToLower(u)
	switch {
	case u == "":
		return ""
	case strings.HasPrefix(l, "https://"), strings.HasPrefix(l, "http://"), strings.HasPrefix(l, "mailto:"):
		return u
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
		return u
	}
	return ""
}
