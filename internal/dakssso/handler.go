package dakssso

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/config"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/platform"
)

// Audience is this receiver's "aud" claim.
const Audience = "lms"

// nonceGrace keeps a used nonce this long past the token's exp.
const nonceGrace = 60

// staffRoles may never be reached through DAK SSO (spec D9).
var staffRoles = []string{"System Manager", "Moderator", "Course Creator", "Batch Evaluator"}

// Enabled reports whether DAK SSO is configured.
func Enabled(cfg config.Config) bool { return cfg.DakSSOURL != "" && cfg.DakSSOSecret != "" }

type handler struct {
	p   *platform.Platform
	au  *auth.Auth
	cfg config.Config
	now func() time.Time
}

// Mount registers GET /sso/dak/start and GET /sso/dak. Callers mount it only
// when Enabled(cfg); without it both routes 404.
func Mount(e *echo.Echo, p *platform.Platform, au *auth.Auth, cfg config.Config) {
	h := &handler{p: p, au: au, cfg: cfg, now: time.Now}
	e.GET("/sso/dak/start", h.start)
	e.GET("/sso/dak", h.callback)
}

func (h *handler) home() string { return "/" + h.cfg.LMSPath }

// StartURL is the local link that begins a DAK login returning to redirectTo.
func StartURL(redirectTo string) string {
	if redirectTo == "" {
		return "/sso/dak/start"
	}
	return "/sso/dak/start?" + url.Values{"redirect-to": {redirectTo}}.Encode()
}

func (h *handler) start(c *echo.Context) error {
	ret := SafeReturn(c.QueryParam("redirect-to"), h.home())
	if c.QueryParam("popup") == "1" {
		c.SetCookie(&http.Cookie{
			Name:     "lms_sso_popup",
			Value:    "1",
			Path:     "/sso/dak",
			HttpOnly: true,
			Secure:   h.cfg.CookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   300,
		})
	}
	sep := "?"
	if strings.Contains(h.cfg.DakSSOURL, "?") {
		sep = "&"
	}
	return c.Redirect(http.StatusFound, h.cfg.DakSSOURL+sep+url.Values{"return": {ret}}.Encode())
}

func page(c *echo.Context, status int, msg, link, linkText string) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	body := `<!doctype html><html lang="id"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<title>Masuk dengan akun DAK</title><style>body{font:14px/1.5 system-ui,sans-serif;display:flex;min-height:100vh;align-items:center;justify-content:center;background:#f8f8f8;margin:0}` +
		`.card{max-width:380px;background:#fff;border:1px solid #e5e5e5;border-radius:8px;padding:28px}a{color:#171717}</style></head>` +
		`<body><div class="card"><p>` + html.EscapeString(msg) + `</p><p><a href="` + html.EscapeString(link) + `">` +
		html.EscapeString(linkText) + `</a></p></div></body></html>`
	return c.HTML(status, body)
}

func (h *handler) invalid(c *echo.Context, ret string) error {
	return page(c, http.StatusBadRequest, "Tautan masuk tidak valid atau kedaluwarsa.", StartURL(ret), "Coba lagi")
}

func (h *handler) callback(c *echo.Context) error {
	ctx := c.Request().Context()
	ret := SafeReturn(c.QueryParam("return"), h.home())
	claims, err := Verify(c.QueryParam("token"), h.cfg.DakSSOSecret, Audience, h.now())
	if err != nil {
		return h.invalid(c, ret)
	}
	fresh, err := h.useNonce(ctx, claims)
	if err != nil {
		return err
	}
	if !fresh {
		return h.invalid(c, ret)
	}
	user, ok, err := h.resolveUser(ctx, claims)
	if err != nil {
		return err
	}
	if !ok {
		return page(c, http.StatusForbidden, "Akun ini tidak bisa masuk lewat DAK.", "/login", "Masuk dengan password")
	}
	act, ok := auth.LoadActor(ctx, h.p.Pool, user)
	if !ok || act.HasAnyRole(staffRoles...) {
		return page(c, http.StatusForbidden, "Akun ini tidak bisa masuk lewat DAK.", "/login", "Masuk dengan password")
	}
	s, err := h.au.CreateSession(ctx, user)
	if err != nil {
		return err
	}
	var fullName, image *string
	_ = h.p.Pool.QueryRow(ctx, `SELECT full_name, user_image FROM "user" WHERE name = $1`, user).Scan(&fullName, &image)
	_, _ = h.p.Pool.Exec(ctx, `UPDATE "user" SET last_login = now() WHERE name = $1`, user)
	h.au.SetLoginCookies(c, s, act, deref(fullName), deref(image))
	c.Response().Header().Set("Cache-Control", "no-store")
	isPopup := c.QueryParam("popup") == "1"
	if ck, err := c.Cookie("lms_sso_popup"); err == nil && ck.Value == "1" {
		isPopup = true
		c.SetCookie(&http.Cookie{
			Name:     "lms_sso_popup",
			Value:    "",
			Path:     "/sso/dak",
			HttpOnly: true,
			Secure:   h.cfg.CookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	if isPopup {
		retJSON, _ := json.Marshal(ret)
		popupHTML := `<!doctype html><html lang="id"><head><meta charset="utf-8"><title>Login Berhasil</title></head><body style="font:14px system-ui,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0"><p>Login berhasil, menutup jendela...</p><script>(function(){var r=` + string(retJSON) + `;var target=window.location.origin+r;if(window.opener&&!window.opener.closed){window.opener.postMessage({type:"dak_sso_success",redirectTo:target},"*");window.close();}else{window.location.replace(r);}})();</script></body></html>`
		return c.HTML(http.StatusOK, popupHTML)
	}
	return c.Redirect(http.StatusFound, ret)
}

// useNonce records the nonce; false means it was already used.
func (h *handler) useNonce(ctx context.Context, cl Claims) (bool, error) {
	if cl.Nonce == "" {
		return false, nil
	}
	if _, err := h.p.Pool.Exec(ctx, `DELETE FROM dak_sso_nonces WHERE expires_at < now()`); err != nil {
		return false, err
	}
	tag, err := h.p.Pool.Exec(ctx, `INSERT INTO dak_sso_nonces(nonce, expires_at) VALUES ($1, to_timestamp($2))
		ON CONFLICT (nonce) DO NOTHING`, cl.Nonce, cl.Exp+nonceGrace)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// resolveUser finds the learner for the token's email, creating one when
// missing. ok=false: the account exists but may not sign in through DAK
// (disabled, Administrator/Guest, System User or a staff role).
func (h *handler) resolveUser(ctx context.Context, cl Claims) (string, bool, error) {
	name, ok, err := h.lookupUser(ctx, cl)
	if errors.Is(err, pgx.ErrNoRows) {
		return h.createUser(ctx, cl)
	}
	return name, ok, err
}

// lookupUser is resolveUser without creation; pgx.ErrNoRows when missing.
func (h *handler) lookupUser(ctx context.Context, cl Claims) (string, bool, error) {
	var (
		name     string
		enabled  int16
		userType *string
		staff    bool
	)
	err := h.p.Pool.QueryRow(ctx, `SELECT u.name, coalesce(u.enabled, 0), u.user_type,
		EXISTS(SELECT 1 FROM has_role r WHERE r.parent = u.name AND r.parenttype = 'User' AND r.role = ANY($2))
		FROM "user" u WHERE lower(u.email) = $1 OR lower(u.name) = $1
		ORDER BY (lower(u.email) = $1) DESC LIMIT 1`, cl.Email, staffRoles).Scan(&name, &enabled, &userType, &staff)
	if err != nil {
		return "", false, err
	}
	if enabled == 0 || name == "Administrator" || name == "Guest" || deref(userType) == "System User" || staff {
		return "", false, nil
	}
	return name, true, nil
}

func (h *handler) createUser(ctx context.Context, cl Claims) (string, bool, error) {
	first, last := splitName(cl.Name)
	doc := document.Doc{"doctype": "User", "name": cl.Email, "email": cl.Email, "first_name": first, "last_name": last,
		"enabled": 1, "user_type": "Website User", "roles": []any{map[string]any{"role": "LMS Student"}}}
	if sub := strings.TrimSpace(cl.Sub); sub != "" {
		if len(sub) > 140 {
			sub = sub[:140]
		}
		doc["external_id"] = sub
	}
	sys := model.Sudo(actor.With(ctx, actor.System))
	if _, err := h.p.Model.Insert(sys, doc); err != nil {
		// A concurrent first login may have created the user meanwhile:
		// look it up again instead of failing.
		if name, ok, lerr := h.lookupUser(ctx, cl); lerr == nil {
			return name, ok, nil
		}
		return "", false, err
	}
	return cl.Email, true, nil
}

// splitName: first word is first_name, the rest last_name.
func splitName(full string) (string, string) {
	f := strings.Fields(full)
	switch len(f) {
	case 0:
		return "", ""
	case 1:
		return f[0], ""
	}
	return f[0], strings.Join(f[1:], " ")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
