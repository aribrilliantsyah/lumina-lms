// Package web serves the SPA shell with Frappe-compatible boot data.
package web

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/config"
	"lms/internal/i18n"
)

//go:embed login.html
var loginHTML string

func init() {
	if !pongo2.FilterExists("tojson") {
		_ = pongo2.RegisterFilter("tojson", func(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
			b, err := json.Marshal(in.Interface())
			if err != nil {
				b = []byte("null")
			}
			// keep </script> out of inline JSON
			s := strings.ReplaceAll(string(b), "</", "<\\/")
			return pongo2.AsSafeValue(s), nil
		})
	}
}

// BootFn adds extra boot keys / meta for a request.
type BootFn func(ctx context.Context, a actor.Actor, appPath string) (boot map[string]any, meta map[string]any)

// Web serves pages.
type Web struct {
	Cfg  config.Config
	Dist fs.FS
	Boot BootFn
	// AppName returns the site's brand name for server-rendered pages.
	AppName func(ctx context.Context) string
	// SignupDisabled reports whether self sign-up is off (env or settings);
	// the login page then hides its "Sign up" link. Nil: Cfg.SignupDisabled.
	SignupDisabled func(ctx context.Context) bool
	once           sync.Once
	tpl            *pongo2.Template
	tplEr          error
}

// New returns a Web. dist is the vite output root (contains lms.html and assets/).
func New(cfg config.Config, dist fs.FS, boot BootFn) *Web {
	return &Web{Cfg: cfg, Dist: dist, Boot: boot}
}

func (w *Web) template() (*pongo2.Template, error) {
	w.once.Do(func() {
		b, err := fs.ReadFile(w.Dist, "lms.html")
		if err != nil {
			b, err = fs.ReadFile(w.Dist, "index.html")
		}
		if err != nil {
			w.tplEr = err
			return
		}
		w.tpl, w.tplEr = pongo2.FromBytes(b)
	})
	return w.tpl, w.tplEr
}

// RenderShell renders the SPA HTML for appPath.
func (w *Web) RenderShell(c *echo.Context, appPath string) error {
	tpl, err := w.template()
	if err != nil {
		return c.HTML(http.StatusServiceUnavailable, "<h1>Frontend not built</h1><p>Run <code>make frontend</code>.</p>")
	}
	ctx := c.Request().Context()
	a := actor.From(ctx)
	boot := map[string]any{
		"frappe_version": "15.0.0",
		"read_only_mode": false,
		"csrf_token":     auth.CSRFToken(ctx),
		"site_name":      w.Cfg.SiteName,
		"lms_path":       w.Cfg.LMSPath,
		"lang":           "id",
		"text_direction": "ltr",
		"date_format":    "dd-mm-yyyy",
	}
	meta := map[string]any{}
	title := "Lumina"
	favicon := "/assets/lms/frontend/favicon.png"
	if w.Boot != nil {
		b, m := w.Boot(ctx, a, appPath)
		for k, v := range b {
			if strings.HasPrefix(k, "_") {
				continue
			}
			boot[k] = v
		}
		for k, v := range m {
			meta[k] = v
		}
		if t, ok := b["_title"].(string); ok && t != "" {
			title = t
		}
		if f, ok := b["_favicon"].(string); ok && f != "" {
			favicon = f
		}
	}
	if ck, err := c.Cookie("lms_lang"); err == nil && (ck.Value == "id" || ck.Value == "en") {
		boot["lang"] = ck.Value
	}
	if lang, _ := boot["lang"].(string); lang != "" {
		boot["translatedMessages"] = i18n.Translations(lang)
	}
	if meta["title"] == nil {
		meta["title"] = title
	}
	if meta["image"] == nil {
		meta["image"] = favicon
	}
	var buf bytes.Buffer
	if err := tpl.ExecuteWriter(pongo2.Context{"boot": boot, "meta": meta, "title": title, "favicon": favicon}, &buf); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	return c.HTMLBlob(http.StatusOK, buf.Bytes())
}

// Mount registers page routes.
func (w *Web) Mount(e *echo.Echo) {
	lms := "/" + w.Cfg.LMSPath
	assets := http.StripPrefix("/assets/lms/frontend/", http.FileServer(http.FS(w.Dist)))
	e.GET("/assets/lms/frontend/*", func(c *echo.Context) error {
		p := strings.TrimPrefix(c.Request().URL.Path, "/assets/lms/frontend/")
		if strings.HasPrefix(p, "assets/") {
			c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		assets.ServeHTTP(c.Response(), c.Request())
		return nil
	})
	shell := func(c *echo.Context) error {
		p := strings.TrimPrefix(c.Request().URL.Path, lms)
		return w.RenderShell(c, strings.Trim(p, "/"))
	}
	e.GET(lms, shell)
	e.GET(lms+"/*", shell)
	// The public homepage (domain/site) owns "/" when it is mounted; without
	// it the root simply opens the app.
	if !hasRoute(e, http.MethodGet, "/") {
		e.GET("/", func(c *echo.Context) error { return c.Redirect(http.StatusFound, lms) })
	}
	for _, p := range []string{"/app", "/app/*", "/desk", "/desk/*", "/me", "/courses", "/courses/*", "/batches", "/batches/*"} {
		pp := p
		e.GET(pp, func(c *echo.Context) error {
			u := c.Request().URL.Path
			if strings.HasPrefix(u, "/courses") || strings.HasPrefix(u, "/batches") {
				return c.Redirect(http.StatusFound, lms+u)
			}
			return c.Redirect(http.StatusFound, lms)
		})
	}
	e.GET("/login", func(c *echo.Context) error {
		if !actor.From(c.Request().Context()).IsGuest() {
			to := c.QueryParam("redirect-to")
			if to == "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
				to = lms
			}
			return c.Redirect(http.StatusFound, to)
		}
		name := "Lumina"
		if w.AppName != nil {
			if n := w.AppName(c.Request().Context()); n != "" {
				name = n
			}
		}
		page := strings.NewReplacer("{{LMS_PATH}}", html.EscapeString(lms), "{{APP_NAME}}", html.EscapeString(name),
			"{{DAK_SSO}}", w.dakSSOButton(c.QueryParam("redirect-to")),
			"{{SIGNUP}}", w.signupLink(c.Request().Context())).Replace(loginHTML)
		c.Response().Header().Set("Cache-Control", "no-store")
		return c.HTML(http.StatusOK, page)
	})
	e.GET("/favicon.ico", func(c *echo.Context) error {
		return c.Redirect(http.StatusFound, "/assets/lms/frontend/favicon.png")
	})
	e.GET("/sw.js", func(c *echo.Context) error { return w.serveDistFile(c, "sw.js") })
	e.GET("/manifest.webmanifest", func(c *echo.Context) error { return w.serveDistFile(c, "manifest.webmanifest") })
}

func (w *Web) signupLink(ctx context.Context) string {
	off := w.Cfg.SignupDisabled
	if w.SignupDisabled != nil {
		off = w.SignupDisabled(ctx)
	}
	if off {
		return ""
	}
	return ` · <a href="/signup" id="su">Sign up</a>`
}

// dakSSOButton is the "Masuk dengan akun DAK" link, or "" when DAK SSO is
// not configured (LMS_DAK_SSO_URL + LMS_DAK_SSO_SECRET).
func (w *Web) dakSSOButton(redirectTo string) string {
	if w.Cfg.DakSSOURL == "" || w.Cfg.DakSSOSecret == "" {
		return ""
	}
	href := "/sso/dak/start"
	popupHref := "/sso/dak/start?popup=1"
	if redirectTo != "" {
		q := url.Values{"redirect-to": {redirectTo}}.Encode()
		href += "?" + q
		popupHref += "&" + q
	}
	return `<a class="sso" href="` + html.EscapeString(href) + `" data-sso-popup="` + html.EscapeString(popupHref) + `">Masuk dengan akun DAK</a><div class="or">atau</div>` +
		`<script>(function(){var a=document.querySelector('[data-sso-popup]');if(!a)return;a.addEventListener('click',function(e){var u=a.getAttribute('data-sso-popup');var w=480,h=680,l=Math.max(0,Math.round((screen.width-w)/2)),t=Math.max(0,Math.round((screen.height-h)/2));var p=window.open(u,'dak_sso_popup','width='+w+',height='+h+',left='+l+',top='+t+',scrollbars=yes,resizable=yes');if(p){e.preventDefault();p.focus();}});window.addEventListener('message',function(e){if(e.origin!==window.location.origin)return;if(e.data&&e.data.type==='dak_sso_success'){window.location.assign(e.data.redirectTo||'/lms');}});})();</script>`
}

func (w *Web) serveDistFile(c *echo.Context, name string) error {
	b, err := fs.ReadFile(w.Dist, path.Clean(name))
	if err != nil {
		return c.NoContent(http.StatusNotFound)
	}
	ct := "application/javascript"
	if strings.HasSuffix(name, ".webmanifest") {
		ct = "application/manifest+json"
	}
	return c.Blob(http.StatusOK, ct, b)
}

func hasRoute(e *echo.Echo, method, path string) bool {
	for _, r := range e.Router().Routes() {
		if r.Method == method && r.Path == path {
			return true
		}
	}
	return false
}
