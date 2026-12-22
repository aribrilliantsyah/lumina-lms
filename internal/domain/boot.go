package domain

import (
	"context"
	"regexp"
	"strings"
	"sync"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/platform"
	"lms/internal/web"
)

// MetaFn returns SEO meta for an app path (nil when it does not apply).
type MetaFn func(ctx context.Context, p *platform.Platform, appPath string) map[string]any

var (
	metaMu  sync.Mutex
	metaFns []MetaFn
)

// AddMeta registers an SEO meta resolver (domain packages call this from Register).
func AddMeta(fn MetaFn) {
	metaMu.Lock()
	metaFns = append(metaFns, fn)
	metaMu.Unlock()
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// StripHTML returns plain text of an HTML fragment.
func StripHTML(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, "")) }

// SignupDisabled reports whether the "Sign up" link is hidden: the env,
// Website Settings or LMS Settings disable_signup — the same condition as the
// site layout (site.go). sign_up itself checks only Website Settings (LMS
// Settings copies its value there on save).
func SignupDisabled(ctx context.Context, p *platform.Platform) bool {
	if p.Cfg.SignupDisabled {
		return true
	}
	q := p.Model.DB(ctx)
	for _, dt := range []string{"Website Settings", "LMS Settings"} {
		if v, _ := p.Store.SingleValue(ctx, q, dt, "disable_signup"); document.ToInt(v) != 0 {
			return true
		}
	}
	return false
}

// Boot returns the boot/meta resolver for the SPA shell.
func Boot(p *platform.Platform) web.BootFn {
	return func(ctx context.Context, a actor.Actor, appPath string) (map[string]any, map[string]any) {
		q := p.Model.DB(ctx)
		ws, _ := p.Store.GetSingle(ctx, q, "Website Settings")
		ss, _ := p.Store.GetSingle(ctx, q, "System Settings")
		ls, _ := p.Store.GetSingle(ctx, q, "LMS Settings")
		lang := "id"
		if !a.IsGuest() {
			if v, err := p.Store.Value(ctx, q, "User", a.User, "language"); err == nil && document.ToString(v) != "" {
				lang = document.ToString(v)
			} else if ss.Str("language") != "" {
				lang = ss.Str("language")
			}
		} else if ss.Str("language") != "" {
			lang = ss.Str("language")
		}
		dir := "ltr"
		switch strings.SplitN(lang, "-", 2)[0] {
		case "ar", "fa", "he", "ur", "ps":
			dir = "rtl"
		}
		boot := map[string]any{
			"lang":            lang,
			"text_direction":  dir,
			"signup_disabled": p.Cfg.SignupDisabled || ws.Bool("disable_signup"),
		}
		if u := p.Cfg.DakCheckoutURL; u != "" {
			boot["dak_checkout_url"] = u
		}
		if df := ss.Str("date_format"); df != "" {
			boot["date_format"] = df
		}
		title := ws.Str("app_name")
		if title == "" {
			title = "Lumina"
		}
		boot["_title"] = title
		if f := ws.Str("favicon"); f != "" {
			boot["_favicon"] = f
		}
		var meta map[string]any
		metaMu.Lock()
		fns := append([]MetaFn{}, metaFns...)
		metaMu.Unlock()
		for _, fn := range fns {
			if m := fn(ctx, p, appPath); m != nil {
				meta = m
				break
			}
		}
		if meta == nil {
			meta = map[string]any{}
		}
		if meta["description"] == nil {
			meta["description"] = ls["meta_description"]
		}
		if meta["image"] == nil && ls.Str("meta_image") != "" {
			meta["image"] = ls.Str("meta_image")
		}
		if kw := ls.Str("meta_keywords"); kw != "" {
			if meta["keywords"] != nil {
				meta["keywords"] = document.ToString(meta["keywords"]) + ", " + kw
			} else {
				meta["keywords"] = kw
			}
		}
		return boot, meta
	}
}
