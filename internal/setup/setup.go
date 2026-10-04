// Package setup runs the first-run wizard: while System Settings.setup_complete
// is off, every page redirects to /setup, where the first administrator account
// and the organisation (name, logo, timezone) are created. Once done, the
// wizard is closed for good.
package setup

import (
	"bytes"
	"context"
	_ "embed"
	"html/template"
	"image"
	_ "image/jpeg" // logo dimensions
	_ "image/png"
	"io"
	"net/http"
	"net/mail"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/install"
	"lms/internal/model"
	"lms/internal/platform"
)

//go:embed setup.html
var pageHTML string

var page = template.Must(template.New("setup").Parse(pageHTML))

// Roles given to the first administrator: full control of the LMS.
var adminRoles = []string{"System Manager", "Moderator", "Course Creator", "Batch Evaluator", "LMS Student"}

const maxLogo = 2 << 20

var (
	usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{3,31}$`)
	logoExt    = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".svg": true}
)

// state caches "setup is complete" so finished sites never hit the DB for it.
type state struct {
	done atomic.Bool
	mu   sync.Mutex // serialises the one setup submission
}

// Register is a no-op: the wizard is pages plus one form endpoint.
func Register(*platform.Platform, *files.Files) error { return nil }

// Mount adds the gate and the wizard routes.
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {
	s := &state{}
	e.Pre(s.gate(p))
	e.GET("/setup", func(c *echo.Context) error { return s.pageHandler(c, p) })
	e.POST("/api/setup", func(c *echo.Context) error { return s.submit(c, p, f) })
}

func (s *state) complete(ctx context.Context, p *platform.Platform) bool {
	if s.done.Load() {
		return true
	}
	if install.SetupComplete(ctx, p.Model) {
		s.done.Store(true)
		return true
	}
	return false
}

// allowedDuringSetup lists what the wizard itself needs.
func allowedDuringSetup(path string) bool {
	switch {
	case path == "/setup", path == "/api/setup", path == "/favicon.ico":
		return true
	case strings.HasPrefix(path, "/assets/"):
		return true
	}
	return false
}

func (s *state) gate(p *platform.Platform) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			path := c.Request().URL.Path
			if s.done.Load() || allowedDuringSetup(path) {
				return next(c)
			}
			if s.complete(c.Request().Context(), p) {
				return next(c)
			}
			if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/socket.io") {
				return c.JSON(http.StatusServiceUnavailable, map[string]any{
					"exc_type": "SetupRequired", "message": "Lumina is not set up yet. Open /setup to finish installation."})
			}
			return c.Redirect(http.StatusFound, "/setup")
		}
	}
}

type pageData struct {
	AppName string
}

func (s *state) pageHandler(c *echo.Context, p *platform.Platform) error {
	if s.complete(c.Request().Context(), p) {
		return c.Redirect(http.StatusFound, "/login")
	}
	var b bytes.Buffer
	if err := page.Execute(&b, pageData{AppName: install.DefaultAppName}); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.HTML(http.StatusOK, b.String())
}

func fail(c *echo.Context, field, msg string) error {
	return c.JSON(http.StatusUnprocessableEntity, map[string]any{"field": field, "message": msg})
}

func (s *state) submit(c *echo.Context, p *platform.Platform, f *files.Files) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := c.Request().Context()
	if s.complete(ctx, p) {
		return c.JSON(http.StatusConflict, map[string]any{"message": "Setup is already complete."})
	}

	fullName := strings.TrimSpace(c.FormValue("full_name"))
	email := strings.ToLower(strings.TrimSpace(c.FormValue("email")))
	username := strings.ToLower(strings.TrimSpace(c.FormValue("username")))
	password := c.FormValue("password")
	org := strings.TrimSpace(c.FormValue("org_name"))
	tz := strings.TrimSpace(c.FormValue("time_zone"))

	switch {
	case fullName == "" || utf8.RuneCountInString(fullName) > 140:
		return fail(c, "full_name", "Enter your full name.")
	case !validEmail(email):
		return fail(c, "email", "Enter a valid email address.")
	case !usernameRe.MatchString(username):
		return fail(c, "username", "Username: 4–32 characters, lowercase letters, digits, dot, dash or underscore.")
	case username == "administrator" || username == "guest":
		return fail(c, "username", "That username is reserved.")
	case utf8.RuneCountInString(password) < 8:
		return fail(c, "password", "Password must be at least 8 characters.")
	case password != c.FormValue("password_confirm"):
		return fail(c, "password_confirm", "Passwords do not match.")
	case org == "" || utf8.RuneCountInString(org) > 100:
		return fail(c, "org_name", "Enter your organisation's name.")
	}
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			tz = ""
		}
	}

	sys := model.Sudo(actor.With(ctx, actor.System))
	var logoURL string
	var squareLogo bool
	if fh, err := c.FormFile("logo"); err == nil && fh != nil && fh.Size > 0 {
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if !logoExt[ext] {
			return fail(c, "logo", "Logo must be a PNG, JPG, WebP or SVG image.")
		}
		if fh.Size > maxLogo {
			return fail(c, "logo", "Logo must be 2 MB or smaller.")
		}
		src, err := fh.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(src, maxLogo+1))
		_ = src.Close()
		if err != nil {
			return err
		}
		if !looksLikeImage(ext, data) {
			return fail(c, "logo", "That file is not a valid image.")
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Height > 0 {
			r := float64(cfg.Width) / float64(cfg.Height)
			squareLogo = r > 0.8 && r < 1.25
		}
		saved, err := f.Save(sys, "logo"+ext, bytes.NewReader(data), false,
			document.Doc{"attached_to_doctype": "Website Settings", "attached_to_name": "Website Settings"})
		if err != nil {
			return err
		}
		logoURL = saved.Str("file_url")
	}

	q := p.Model.DB(sys)
	var taken bool
	_ = q.QueryRow(sys, `SELECT EXISTS(SELECT 1 FROM "user" WHERE lower(name) = $1 OR lower(email) = $1 OR lower(username) = $2)`,
		email, username).Scan(&taken)
	if taken {
		return fail(c, "email", "A user with this email or username already exists.")
	}

	err := p.Model.Tx(sys, func(ctx context.Context, _ pgx.Tx) error {
		first, last := splitName(fullName)
		roles := []any{}
		for _, r := range adminRoles {
			roles = append(roles, map[string]any{"role": r})
		}
		if _, err := p.Model.Insert(ctx, document.Doc{"doctype": "User", "name": email, "email": email,
			"first_name": first, "last_name": last, "username": username, "enabled": 1,
			"user_type": "System User", "roles": roles, "time_zone": nilIfEmpty(tz)}); err != nil {
			return err
		}
		if err := auth.SetPassword(ctx, p.Model.DB(ctx), email, password); err != nil {
			return err
		}
		ws := document.Doc{"app_name": org}
		if logoURL != "" {
			ws["banner_image"] = logoURL
			ws["app_logo"] = logoURL
			if squareLogo || strings.HasSuffix(logoURL, ".svg") {
				ws["favicon"] = logoURL
			}
		}
		if _, err := p.Store.Update(ctx, p.Model.DB(ctx), actor.System, "Website Settings", "Website Settings", ws); err != nil {
			return err
		}
		ss := document.Doc{"setup_complete": 1}
		if tz != "" {
			ss["time_zone"] = tz
		}
		if _, err := p.Store.Update(ctx, p.Model.DB(ctx), actor.System, "System Settings", "System Settings", ss); err != nil {
			return err
		}
		if contact := strings.TrimSpace(c.FormValue("contact_email")); contact != "" && validEmail(contact) {
			if _, err := p.Store.Update(ctx, p.Model.DB(ctx), actor.System, "LMS Settings", "LMS Settings",
				document.Doc{"contact_us_email": contact}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if compat.IsExc(err, "ValidationError") || compat.IsExc(err, "DuplicateEntryError") {
			return fail(c, "", err.Error())
		}
		return err
	}
	s.done.Store(true)
	p.Log.Info("setup complete", "admin", email, "organisation", org)

	// Sign the new administrator in so the wizard ends inside the app.
	if sess, err := p.Auth.CreateSession(ctx, email); err == nil {
		if act, ok := auth.LoadActor(ctx, p.Pool, email); ok {
			p.Auth.SetLoginCookies(c, sess, act, fullName, "")
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"message": "ok", "redirect": "/" + p.Cfg.LMSPath})
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

func splitName(full string) (string, string) {
	parts := strings.Fields(full)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return strings.Join(parts[:len(parts)-1], " "), parts[len(parts)-1]
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// looksLikeImage sniffs the content so a renamed file cannot pose as a logo.
func looksLikeImage(ext string, data []byte) bool {
	if ext == ".svg" {
		head := strings.ToLower(string(data[:min(len(data), 1024)]))
		return strings.Contains(head, "<svg") && !strings.Contains(strings.ToLower(string(data)), "<script")
	}
	ct := http.DetectContentType(data)
	return strings.HasPrefix(ct, "image/png") || strings.HasPrefix(ct, "image/jpeg") || strings.HasPrefix(ct, "image/webp")
}
