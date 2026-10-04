// Package auth implements passwords, sessions, login/logout and CSRF.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/config"
	"lms/internal/store"
)

const sessionTTL = 7 * 24 * time.Hour

// Session is a logged-in session.
type Session struct {
	SID       string
	User      string
	CSRFToken string
	LastSeen  time.Time
}

// Auth owns session handling.
type Auth struct {
	Pool  *pgxpool.Pool
	Store *store.Store
	Cfg   config.Config

	throttleMu sync.Mutex
	throttle   map[string][]time.Time
}

// New returns an Auth.
func New(pool *pgxpool.Pool, st *store.Store, cfg config.Config) *Auth {
	return &Auth{Pool: pool, Store: st, Cfg: cfg, throttle: map[string][]time.Time{}}
}

func randHex(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// SetPassword stores an argon2id hash.
func SetPassword(ctx context.Context, q store.DB, user, plain string) error {
	h, err := argon2id.CreateHash(plain, argon2id.DefaultParams)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO user_password(user_name, hash) VALUES ($1,$2)
		ON CONFLICT (user_name) DO UPDATE SET hash = EXCLUDED.hash`, user, h)
	return err
}

// CheckPassword verifies a password.
func CheckPassword(ctx context.Context, q store.DB, user, plain string) (bool, error) {
	var h string
	err := q.QueryRow(ctx, "SELECT hash FROM user_password WHERE user_name = $1", user).Scan(&h)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return argon2id.ComparePasswordAndHash(plain, h)
}

// Roles loads a user's roles (plus All).
func Roles(ctx context.Context, q store.DB, user string) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT role FROM has_role WHERE parent = $1 AND parenttype = 'User'", user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roles := []string{"All"}
	for rows.Next() {
		var r *string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		if r != nil && *r != "" {
			roles = append(roles, *r)
		}
	}
	return roles, rows.Err()
}

// LoadActor builds the actor for user (Guest when disabled/missing).
func LoadActor(ctx context.Context, q store.DB, user string) (actor.Actor, bool) {
	var enabled int16
	err := q.QueryRow(ctx, "SELECT enabled FROM \"user\" WHERE name = $1", user).Scan(&enabled)
	if err != nil || enabled == 0 {
		return actor.Guest, false
	}
	roles, err := Roles(ctx, q, user)
	if err != nil {
		return actor.Guest, false
	}
	return actor.Actor{User: user, Roles: roles}, true
}

func (a *Auth) loadSession(ctx context.Context, sid string) (*Session, error) {
	if sid == "" {
		return nil, nil
	}
	s := &Session{SID: sid}
	err := a.Pool.QueryRow(ctx, `SELECT user_name, csrf_token, last_seen FROM sessions WHERE sid = $1 AND expires_at > now()`, sid).
		Scan(&s.User, &s.CSRFToken, &s.LastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if time.Since(s.LastSeen) > time.Minute {
		_, _ = a.Pool.Exec(ctx, `UPDATE sessions SET last_seen = now(), expires_at = now() + $2::interval WHERE sid = $1`, sid, "168 hours")
	}
	return s, nil
}

// CreateSession inserts a new session for user.
func (a *Auth) CreateSession(ctx context.Context, user string) (*Session, error) {
	s := &Session{SID: randHex(56), User: user, CSRFToken: randHex(32)}
	_, err := a.Pool.Exec(ctx, `INSERT INTO sessions(sid, user_name, csrf_token, expires_at) VALUES ($1,$2,$3, now() + $4::interval)`,
		s.SID, user, s.CSRFToken, "168 hours")
	return s, err
}

type sessKey struct{}

// SessionFrom returns the session in ctx.
func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessKey{}).(*Session)
	return s
}

// CSRFToken returns the session CSRF token ("" for guest).
func CSRFToken(ctx context.Context) string {
	if s := SessionFrom(ctx); s != nil {
		return s.CSRFToken
	}
	return ""
}

func (a *Auth) cookie(name, value string, maxAge int, httpOnly bool) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: httpOnly,
		SameSite: http.SameSiteLaxMode, Secure: a.Cfg.CookieSecure}
}

func (a *Auth) clearCookies(c *echo.Context) {
	c.SetCookie(a.cookie("sid", "", -1, true))
	c.SetCookie(a.cookie("user_id", "Guest", int(sessionTTL.Seconds()), false))
	for _, n := range []string{"full_name", "system_user", "user_image"} {
		c.SetCookie(a.cookie(n, "", -1, false))
	}
}

var csrfExempt = []string{"/api/method/login", "/api/method/logout", "/socket.io/"}

// Middleware resolves the session and enforces CSRF.
func (a *Auth) Middleware(dev bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			ctx := req.Context()
			var sess *Session
			ac := actor.Guest
			if ck, err := req.Cookie("sid"); err == nil && ck.Value != "" {
				s, err := a.loadSession(ctx, ck.Value)
				if err != nil {
					return err
				}
				if s != nil {
					if act, ok := LoadActor(ctx, a.Pool, s.User); ok {
						sess, ac = s, act
					}
				}
				if sess == nil {
					a.clearCookies(c)
				}
			} else if uc, err := req.Cookie("user_id"); err != nil || uc.Value == "" {
				// First visit: say "Guest" explicitly, as Frappe does. The SPA reads
				// this cookie to tell a guest from a signed-in user; without it a
				// new visitor was treated as signed in and bounced to /login
				// instead of seeing the course list.
				c.SetCookie(a.cookie("user_id", "Guest", int(sessionTTL.Seconds()), false))
			}
			if sess != nil && req.Method != http.MethodGet && req.Method != http.MethodHead && req.Method != http.MethodOptions {
				exempt := false
				for _, p := range csrfExempt {
					if strings.HasPrefix(req.URL.Path, p) {
						exempt = true
					}
				}
				if !exempt && req.Header.Get("X-Frappe-CSRF-Token") != sess.CSRFToken {
					return compat.WriteError(c, compat.CSRF("Invalid Request"), dev)
				}
			}
			ctx = actor.With(ctx, ac)
			ctx = context.WithValue(ctx, sessKey{}, sess)
			c.SetRequest(req.WithContext(ctx))
			return next(c)
		}
	}
}

// SessionFromCookieHeader resolves an actor from a raw Cookie header.
func (a *Auth) SessionFromCookieHeader(ctx context.Context, header string) (actor.Actor, bool) {
	r := &http.Request{Header: http.Header{"Cookie": []string{header}}}
	ck, err := r.Cookie("sid")
	if err != nil {
		return actor.Guest, false
	}
	s, err := a.loadSession(ctx, ck.Value)
	if err != nil || s == nil {
		return actor.Guest, false
	}
	return LoadActor(ctx, a.Pool, s.User)
}

func (a *Auth) throttled(usr string) bool {
	a.throttleMu.Lock()
	defer a.throttleMu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	var keep []time.Time
	for _, t := range a.throttle[usr] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	a.throttle[usr] = keep
	return len(keep) >= 5
}

func (a *Auth) fail(usr string) {
	a.throttleMu.Lock()
	a.throttle[usr] = append(a.throttle[usr], time.Now())
	a.throttleMu.Unlock()
}

// ResolveLogin maps an email/username to the user name.
func (a *Auth) ResolveLogin(ctx context.Context, usr string) (string, bool) {
	var name string
	err := a.Pool.QueryRow(ctx, `SELECT name FROM "user" WHERE lower(name) = lower($1) OR lower(email) = lower($1) OR lower(username) = lower($1) LIMIT 1`, strings.TrimSpace(usr)).Scan(&name)
	return name, err == nil
}

// SetLoginCookies sets sid and the Frappe info cookies.
func (a *Auth) SetLoginCookies(c *echo.Context, s *Session, act actor.Actor, fullName, image string) {
	age := int(sessionTTL.Seconds())
	c.SetCookie(a.cookie("sid", s.SID, age, true))
	c.SetCookie(a.cookie("user_id", s.User, age, false))
	c.SetCookie(a.cookie("full_name", fullName, age, false))
	sys := "no"
	if act.HasAnyRole("System Manager", "Moderator", "Course Creator", "Batch Evaluator") {
		sys = "yes"
	}
	c.SetCookie(a.cookie("system_user", sys, age, false))
	c.SetCookie(a.cookie("user_image", image, age, false))
}

// Register adds login/logout/session methods.
func (a *Auth) Register(r *compat.Registry) {
	r.Register(compat.Method{Name: "login", AllowGuest: true, Methods: []string{http.MethodPost}, Raw: true,
		Handler: func(c *echo.Context, args compat.Args) (any, error) {
			ctx := c.Request().Context()
			usr, pwd := args.String("usr"), args.String("pwd")
			if a.throttled(strings.ToLower(usr)) {
				return nil, compat.RateLimited("Too many failed login attempts. Try again later.")
			}
			name, ok := a.ResolveLogin(ctx, usr)
			if ok {
				ok, _ = CheckPassword(ctx, a.Pool, name, pwd)
			}
			var act actor.Actor
			if ok {
				act, ok = LoadActor(ctx, a.Pool, name)
			}
			if !ok {
				a.fail(strings.ToLower(usr))
				return nil, compat.Authentication("Invalid login credentials")
			}
			s, err := a.CreateSession(ctx, name)
			if err != nil {
				return nil, err
			}
			var fullName, image *string
			_ = a.Pool.QueryRow(ctx, `SELECT full_name, user_image FROM "user" WHERE name = $1`, name).Scan(&fullName, &image)
			_, _ = a.Pool.Exec(ctx, `UPDATE "user" SET last_login = now() WHERE name = $1`, name)
			fn, img := deref(fullName), deref(image)
			a.SetLoginCookies(c, s, act, fn, img)
			return nil, c.JSON(http.StatusOK, map[string]any{
				"message": "Logged In", "home_page": "/" + a.Cfg.LMSPath, "full_name": fn,
			})
		}})
	r.Register(compat.Method{Name: "logout", AllowGuest: true, Handler: func(c *echo.Context, _ compat.Args) (any, error) {
		if s := SessionFrom(c.Request().Context()); s != nil {
			_, _ = a.Pool.Exec(c.Request().Context(), "DELETE FROM sessions WHERE sid = $1", s.SID)
		}
		a.clearCookies(c)
		return nil, nil
	}})
	r.Register(compat.Method{Name: "frappe.sessions.clear", Handler: func(c *echo.Context, _ compat.Args) (any, error) {
		s := SessionFrom(c.Request().Context())
		if s == nil {
			return nil, compat.Authentication("Not permitted")
		}
		_, err := a.Pool.Exec(c.Request().Context(), "DELETE FROM sessions WHERE user_name = $1 AND sid <> $2", s.User, s.SID)
		return nil, err
	}})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
