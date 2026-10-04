// Package extapi is the external REST API (/api/v1) other platforms use to
// manage participants. Every call needs an API key (Settings → API Keys); every
// call, accepted or not, is written to api_request_log.
//
// Leak protection:
//   - keys are stored hashed (SHA-256) and shown once, at creation;
//   - keys can be scoped, restricted to IPs/CIDRs, rate-limited and expired;
//   - a key is only accepted in the Authorization header, never a query string;
//   - a key used from many IPs or failing repeatedly raises an alert in the log
//     view, and admins can revoke or rotate it in one click.
package extapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/platform"
)

// Scopes a key can hold.
const (
	ScopeParticipantsRead  = "participants:read"
	ScopeParticipantsWrite = "participants:write"
	ScopeEnrollmentsWrite  = "enrollments:write"
	ScopeCoursesRead       = "courses:read"
)

// AllScopes lists every scope, in display order.
var AllScopes = []string{ScopeCoursesRead, ScopeParticipantsRead, ScopeParticipantsWrite, ScopeEnrollmentsWrite}

const keyPrefix = "lmk_"

// Key is an API key row (never the secret itself).
type Key struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Prefix         string     `json:"prefix"`
	Scopes         []string   `json:"scopes"`
	AllowedIPs     []string   `json:"allowed_ips"`
	AllowedOrigins []string   `json:"allowed_origins"`
	RateLimit      int        `json:"rate_limit"`
	ExpiresAt      *time.Time `json:"expires_at"`
	RevokedAt      *time.Time `json:"revoked_at"`
	RevokedReason  string     `json:"revoked_reason"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	LastUsedIP     string     `json:"last_used_ip"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Status is "active", "revoked" or "expired".
func (k Key) Status(now time.Time) string {
	switch {
	case k.RevokedAt != nil:
		return "revoked"
	case k.ExpiresAt != nil && !k.ExpiresAt.After(now):
		return "expired"
	}
	return "active"
}

// HasScope reports whether the key holds scope.
func (k Key) HasScope(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// API wires the external API onto the platform.
type API struct {
	P       *platform.Platform
	limiter *limiter
	now     func() time.Time
}

// New returns the API service.
func New(p *platform.Platform) *API {
	return &API{P: p, limiter: newLimiter(), now: time.Now}
}

// NewSecret returns a fresh key "lmk_<prefix>_<secret>" and its display prefix.
func NewSecret() (full, prefix string, err error) {
	b := make([]byte, 30)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	enc := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
	prefix = keyPrefix + enc[:8]
	return prefix + "_" + enc[8:], prefix, nil
}

// Hash is the stored form of a key.
func Hash(full string) string {
	h := sha256.Sum256([]byte(full))
	return hex.EncodeToString(h[:])
}

const keyCols = `id, name, prefix, scopes, allowed_ips, allowed_origins, rate_limit, expires_at, revoked_at, revoked_reason,
	last_used_at, last_used_ip, created_by, created_at`

func scanKey(row pgx.Row) (Key, error) {
	var k Key
	err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.Scopes, &k.AllowedIPs, &k.AllowedOrigins, &k.RateLimit, &k.ExpiresAt, &k.RevokedAt,
		&k.RevokedReason, &k.LastUsedAt, &k.LastUsedIP, &k.CreatedBy, &k.CreatedAt)
	return k, err
}

// Outcomes recorded in api_request_log.
const (
	OutcomeOK           = "ok"
	OutcomeMissingKey   = "missing_key"
	OutcomeInvalidKey   = "invalid_key"
	OutcomeRevoked      = "revoked"
	OutcomeExpired      = "expired"
	OutcomeIPDenied     = "ip_denied"
	OutcomeOriginDenied = "origin_denied"
	OutcomeScopeDenied  = "scope_denied"
	OutcomeRateLimited  = "rate_limited"
	OutcomeError        = "error"
	OutcomeClientError  = "client_error"
)

type ctxKey struct{}

// KeyFrom returns the authenticated key of an API request.
func KeyFrom(ctx context.Context) (Key, bool) {
	k, ok := ctx.Value(ctxKey{}).(Key)
	return k, ok
}

// apiError is the JSON error body of the external API.
type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func jsonError(c *echo.Context, status int, code, msg string) error {
	var e apiError
	e.Error.Code, e.Error.Message = code, msg
	return c.JSON(status, e)
}

// requestInfo is what the log middleware learns while the request runs.
type requestInfo struct {
	keyID     *int64
	keyPrefix string
	outcome   string
	errMsg    string
}

type infoKey struct{}

func info(c *echo.Context) *requestInfo {
	if ri, ok := c.Request().Context().Value(infoKey{}).(*requestInfo); ok {
		return ri
	}
	return &requestInfo{}
}

// presentedKey reads "Authorization: Bearer <key>" or "X-API-Key: <key>".
func presentedKey(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			return strings.TrimSpace(h[7:])
		}
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

// prefixOf returns the display prefix of a presented key, for logging only.
func prefixOf(full string) string {
	if !strings.HasPrefix(full, keyPrefix) || len(full) < len(keyPrefix)+8 {
		if len(full) > 8 {
			return full[:8] + "…"
		}
		return ""
	}
	return full[:len(keyPrefix)+8]
}

// logMiddleware records every /api/v1 call after it finishes.
func (a *API) logMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		start := a.now()
		ri := &requestInfo{}
		req := c.Request()
		c.SetRequest(req.WithContext(context.WithValue(req.Context(), infoKey{}, ri)))
		err := next(c)
		status := http.StatusOK
		if r, _ := echo.UnwrapResponse(c.Response()); r != nil && r.Status != 0 {
			status = r.Status
		}
		var he *echo.HTTPError
		if err != nil && errors.As(err, &he) {
			status = he.Code
		} else if err != nil {
			status = http.StatusInternalServerError
		}
		outcome := ri.outcome
		if outcome == "" {
			switch {
			case err != nil || status >= 500:
				outcome = OutcomeError
			case status >= 400:
				outcome = OutcomeClientError
			default:
				outcome = OutcomeOK
			}
		}
		msg := ri.errMsg
		if msg == "" && err != nil {
			msg = err.Error()
		}
		ua := req.UserAgent()
		if len(ua) > 300 {
			ua = ua[:300]
		}
		path := req.URL.Path
		if req.URL.RawQuery != "" {
			path += "?" + redactQuery(req.URL.RawQuery)
		}
		_, logErr := a.P.Pool.Exec(context.WithoutCancel(req.Context()), `INSERT INTO api_request_log
			(key_id, key_prefix, method, path, status, outcome, ip, user_agent, duration_ms, error)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			ri.keyID, ri.keyPrefix, req.Method, truncate(path, 500), status, outcome, c.RealIP(), ua,
			int(a.now().Sub(start).Milliseconds()), truncate(msg, 500))
		if logErr != nil {
			a.P.Log.Warn("api log write failed", "err", logErr)
		}
		return err
	}
}

// redactQuery drops any key-looking query parameter before it is logged.
func redactQuery(q string) string {
	parts := strings.Split(q, "&")
	for i, p := range parts {
		k := strings.ToLower(strings.SplitN(p, "=", 2)[0])
		if strings.Contains(k, "key") || strings.Contains(k, "token") || strings.Contains(k, "secret") || strings.Contains(p, keyPrefix) {
			parts[i] = strings.SplitN(p, "=", 2)[0] + "=[redacted]"
		}
	}
	return strings.Join(parts, "&")
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// authMiddleware checks the key, its state, IP allowlist and rate limit.
func (a *API) authMiddleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ri := info(c)
		req := c.Request()
		if q := req.URL.Query(); q.Get("api_key") != "" || q.Get("key") != "" || strings.Contains(req.URL.RawQuery, keyPrefix) {
			ri.outcome, ri.errMsg = OutcomeInvalidKey, "key sent in the query string"
			// Name the exposed key (without accepting the request) so it can be rotated.
			for _, vals := range q {
				for _, v := range vals {
					var id int64
					if a.P.Pool.QueryRow(req.Context(), `SELECT id FROM api_keys WHERE key_hash = $1`, Hash(v)).Scan(&id) == nil {
						ri.keyID, ri.keyPrefix = &id, prefixOf(v)
					}
				}
			}
			return jsonError(c, http.StatusUnauthorized, "key_in_url",
				"Send the API key in the Authorization header, never in the URL. Treat this key as exposed and rotate it.")
		}
		full := presentedKey(req)
		if full == "" {
			ri.outcome = OutcomeMissingKey
			return jsonError(c, http.StatusUnauthorized, "missing_key", "Missing API key. Send it as 'Authorization: Bearer <key>'.")
		}
		ri.keyPrefix = prefixOf(full)
		k, err := scanKey(a.P.Pool.QueryRow(req.Context(), `SELECT `+keyCols+` FROM api_keys WHERE key_hash = $1`, Hash(full)))
		// Lookup is by hash, so timing does not reveal how much of a key matched.
		if err != nil {
			ri.outcome = OutcomeInvalidKey
			return jsonError(c, http.StatusUnauthorized, "invalid_key", "Invalid API key.")
		}
		ri.keyID = &k.ID
		switch k.Status(a.now()) {
		case "revoked":
			ri.outcome = OutcomeRevoked
			return jsonError(c, http.StatusUnauthorized, "revoked_key", "This API key has been revoked.")
		case "expired":
			ri.outcome = OutcomeExpired
			return jsonError(c, http.StatusUnauthorized, "expired_key", "This API key has expired.")
		}
		ip := c.RealIP()
		if !ipAllowed(ip, k.AllowedIPs) {
			ri.outcome, ri.errMsg = OutcomeIPDenied, "ip "+ip+" not in allowlist"
			return jsonError(c, http.StatusForbidden, "ip_not_allowed", "This API key cannot be used from this IP address.")
		}
		// A browser call carries an Origin. It must be one this key lists: a
		// server key showing up in someone's web page has leaked.
		if origin := req.Header.Get("Origin"); origin != "" {
			if !originAllowed(origin, k.AllowedOrigins) {
				ri.outcome, ri.errMsg = OutcomeOriginDenied, "origin "+truncate(origin, 100)+" not allowed"
				return jsonError(c, http.StatusForbidden, "origin_not_allowed", "This API key cannot be used from this website.")
			}
			h := c.Response().Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
		}
		if ok, retry := a.limiter.allow(k.ID, k.RateLimit, a.now()); !ok {
			ri.outcome = OutcomeRateLimited
			c.Response().Header().Set("Retry-After", retry)
			return jsonError(c, http.StatusTooManyRequests, "rate_limited", "Too many requests for this API key. Slow down.")
		}
		_, _ = a.P.Pool.Exec(req.Context(), `UPDATE api_keys SET last_used_at = now(), last_used_ip = $2 WHERE id = $1`, k.ID, ip)
		c.SetRequest(req.WithContext(context.WithValue(req.Context(), ctxKey{}, k)))
		return next(c)
	}
}

// requireScope guards one route.
func requireScope(scope string, h echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		k, _ := KeyFrom(c.Request().Context())
		if !k.HasScope(scope) {
			ri := info(c)
			ri.outcome, ri.errMsg = OutcomeScopeDenied, "missing scope "+scope
			return jsonError(c, http.StatusForbidden, "insufficient_scope", "This API key lacks the '"+scope+"' scope.")
		}
		return h(c)
	}
}

func originAllowed(origin string, allowed []string) bool {
	origin = strings.TrimRight(strings.ToLower(origin), "/")
	for _, a := range allowed {
		if strings.TrimRight(strings.ToLower(a), "/") == origin {
			return true
		}
	}
	return false
}

// ValidOrigin reports whether s is a bare web origin like https://example.com.
func ValidOrigin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.User == nil
}

// corsPreflight answers OPTIONS for origins listed on any active key. The
// real request is checked against the key it carries.
func (a *API) corsPreflight(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		req := c.Request()
		origin := req.Header.Get("Origin")
		if req.Method != http.MethodOptions || origin == "" {
			return next(c)
		}
		var ok bool
		_ = a.P.Pool.QueryRow(req.Context(), `SELECT EXISTS(SELECT 1 FROM api_keys WHERE revoked_at IS NULL
			AND (expires_at IS NULL OR expires_at > now()) AND $1 = ANY(allowed_origins))`,
			strings.TrimRight(strings.ToLower(origin), "/")).Scan(&ok)
		if !ok {
			info(c).outcome, info(c).errMsg = OutcomeOriginDenied, "preflight from "+truncate(origin, 100)
			return c.NoContent(http.StatusForbidden)
		}
		h := c.Response().Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", "GET")
		h.Set("Access-Control-Allow-Headers", "Authorization, X-API-Key")
		h.Set("Access-Control-Max-Age", "600")
		h.Add("Vary", "Origin")
		return c.NoContent(http.StatusNoContent)
	}
}

func ipAllowed(ip string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	parsed := net.ParseIP(ip)
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if strings.Contains(a, "/") {
			if _, n, err := net.ParseCIDR(a); err == nil && parsed != nil && n.Contains(parsed) {
				return true
			}
			continue
		}
		if a == ip || (parsed != nil && parsed.Equal(net.ParseIP(a))) {
			return true
		}
	}
	return false
}

// ValidIPEntry reports whether s is an IP address or CIDR.
func ValidIPEntry(s string) bool {
	if strings.Contains(s, "/") {
		_, _, err := net.ParseCIDR(s)
		return err == nil
	}
	return net.ParseIP(s) != nil
}

// limiter is a per-key sliding one-minute window.
type limiter struct {
	mu   sync.Mutex
	hits map[int64][]time.Time
}

func newLimiter() *limiter { return &limiter{hits: map[int64][]time.Time{}} }

func (l *limiter) allow(id int64, perMinute int, now time.Time) (bool, string) {
	if perMinute <= 0 {
		return true, ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := now.Add(-time.Minute)
	keep := l.hits[id][:0]
	for _, t := range l.hits[id] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= perMinute {
		l.hits[id] = keep
		wait := keep[0].Add(time.Minute).Sub(now)
		return false, itoa(int(wait.Seconds()) + 1)
	}
	l.hits[id] = append(keep, now)
	return true, ""
}

func itoa(n int) string {
	if n <= 0 {
		return "1"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
