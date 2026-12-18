package extapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/community"
	"lms/internal/domain/payment"
	"lms/internal/files"
	"lms/internal/platform"
)

// logRetention is how long api_request_log rows are kept.
const logRetention = 90 * 24 * time.Hour

// Register adds the admin methods behind Settings → API Keys / API Logs.
func Register(p *platform.Platform, _ *files.Files) error {
	a := New(p)
	r := p.Methods
	admin := func(fn func(c *echo.Context, args compat.Args) (any, error)) compat.Handler {
		return func(c *echo.Context, args compat.Args) (any, error) {
			if !actor.From(c.Request().Context()).IsSystemManager() {
				return nil, compat.Permission("Only a System Manager can manage API keys.")
			}
			return fn(c, args)
		}
	}
	r.Add("lms.api_keys.list", admin(a.listKeys))
	r.Register(compat.Method{Name: "lms.api_keys.create", Methods: []string{http.MethodPost}, Handler: admin(a.createKey)})
	r.Register(compat.Method{Name: "lms.api_keys.update", Methods: []string{http.MethodPost}, Handler: admin(a.updateKey)})
	r.Register(compat.Method{Name: "lms.api_keys.revoke", Methods: []string{http.MethodPost}, Handler: admin(a.revokeKey)})
	r.Register(compat.Method{Name: "lms.api_keys.rotate", Methods: []string{http.MethodPost}, Handler: admin(a.rotateKey)})
	r.Add("lms.api_keys.logs", admin(a.listLogs))
	r.Add("lms.api_keys.alerts", admin(a.alertsMethod))
	p.Periodic("api_request_log.prune", "@daily", func(ctx context.Context) error {
		_, err := p.Pool.Exec(ctx, `DELETE FROM api_request_log WHERE at < now() - $1::interval`, "90 days")
		return err
	})
	SendInvite = func(ctx context.Context, c *echo.Context, user string) (bool, error) {
		return community.SendInvite(ctx, p, c, user)
	}
	return nil
}

// Mount adds the /api/v1 routes.
func Mount(p *platform.Platform, e *echo.Echo, _ *files.Files) {
	a := New(p)
	g := e.Group("/api/v1", a.logMiddleware, noStore, a.corsPreflight)
	g.GET("", a.index)
	g.GET("/openapi.json", a.openapi)
	k := g.Group("", a.authMiddleware)
	k.GET("/me", a.whoami)
	k.GET("/courses", requireScope(ScopeCoursesRead, a.listCourses))
	k.GET("/courses/:id", requireScope(ScopeCoursesRead, a.getCourse))
	k.GET("/batches", requireScope(ScopeCoursesRead, a.listBatches))
	k.GET("/batches/:id", requireScope(ScopeCoursesRead, a.getBatch))
	k.GET("/programs", requireScope(ScopeCoursesRead, a.listPrograms))
	k.GET("/programs/:id", requireScope(ScopeCoursesRead, a.getProgram))
	k.GET("/categories", requireScope(ScopeCoursesRead, a.listCategories))
	k.GET("/participants", requireScope(ScopeParticipantsRead, a.listParticipants))
	k.GET("/participants/:id", requireScope(ScopeParticipantsRead, a.getParticipant))
	k.GET("/participants/:id/trainings", requireScope(ScopeParticipantsRead, a.getParticipantTrainings))
	k.POST("/participants", requireScope(ScopeParticipantsWrite, a.createParticipant))
	k.PATCH("/participants/:id", requireScope(ScopeParticipantsWrite, a.updateParticipant))
	k.DELETE("/participants/:id", requireScope(ScopeParticipantsWrite, a.deactivateParticipant))
	k.POST("/participants/:id/enrollments", requireScope(ScopeEnrollmentsWrite, a.enroll))
	k.DELETE("/participants/:id/enrollments/:type/:target", requireScope(ScopeEnrollmentsWrite, a.unenroll))
	k.POST("/payments/qris/status", requireScope(ScopeEnrollmentsWrite, a.qrisPaymentHook))
	g.Any("/*", func(c *echo.Context) error {
		return jsonError(c, http.StatusNotFound, "not_found", "Unknown endpoint. See /api/v1/openapi.json.")
	})
}

func noStore(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		c.Response().Header().Set("Cache-Control", "no-store")
		return next(c)
	}
}

func (a *API) index(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{"name": "Lumina API", "version": "v1", "spec": "/api/v1/openapi.json"})
}

func (a *API) whoami(c *echo.Context) error {
	k, _ := KeyFrom(c.Request().Context())
	return c.JSON(http.StatusOK, map[string]any{"data": map[string]any{"key": k.Prefix, "name": k.Name,
		"scopes": k.Scopes, "rate_limit": k.RateLimit, "expires_at": k.ExpiresAt}})
}

type qrisHookInput struct {
	OrderID           string          `json:"order_id"`
	OrderIDCamel      string          `json:"orderId"`
	Amount            *int64          `json:"amount"`
	Status            string          `json:"status"`
	MerchantReference string          `json:"merchant_reference"`
	MerchantRefCamel  string          `json:"merchantReference"`
	PaidAt            string          `json:"paidAt"`
	PaidAtSnake       string          `json:"paid_at"`
	Note              string          `json:"note"`
	RawPayload        json.RawMessage `json:"rawPayload"`
	RawPayloadSnake   json.RawMessage `json:"raw_payload"`
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (a *API) qrisPaymentHook(c *echo.Context) error {
	var in qrisHookInput
	if err := bind(c, &in); err != nil {
		return badBody(c, err)
	}
	orderID := firstNonEmpty(in.OrderID, in.OrderIDCamel)
	merchantRef := firstNonEmpty(in.MerchantReference, in.MerchantRefCamel)
	order, err := payment.ProcessQRISPaymentHook(a.sys(c), a.P, orderID, in.Amount, in.Status, merchantRef, in.Note)
	if err != nil {
		switch {
		case errors.Is(err, payment.ErrQRISOrderNotFound):
			return jsonError(c, http.StatusNotFound, "not_found", "Pembayaran tidak ditemukan.")
		case errors.Is(err, payment.ErrQRISAmountAmbiguous):
			return jsonError(c, http.StatusConflict, "ambiguous_amount", "Nominal pembayaran ambigu.")
		default:
			return err
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"data": order})
}

func setPassword(ctx context.Context, a *API, user, pw string) error {
	return auth.SetPassword(ctx, a.P.Pool, user, pw)
}

// ---- admin: keys ----

func (a *API) listKeys(c *echo.Context, _ compat.Args) (any, error) {
	ctx := c.Request().Context()
	rows, err := a.P.Pool.Query(ctx, `SELECT `+keyCols+` FROM api_keys ORDER BY revoked_at IS NOT NULL, created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := a.now()
	out := []map[string]any{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		var calls24, fails24 int64
		_ = a.P.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE outcome <> 'ok')
			FROM api_request_log WHERE key_id = $1 AND at > now() - interval '24 hours'`, k.ID).Scan(&calls24, &fails24)
		out = append(out, map[string]any{"key": k, "status": k.Status(now), "calls_24h": calls24, "failures_24h": fails24})
	}
	return map[string]any{"keys": out, "scopes": AllScopes}, rows.Err()
}

type keyInput struct {
	name      string
	scopes    []string
	ips       []string
	origins   []string
	rateLimit int
	expiresAt *time.Time
}

func parseKeyInput(args compat.Args, partial bool) (keyInput, error) {
	var in keyInput
	in.name = strings.TrimSpace(args.String("name"))
	if !partial && in.name == "" {
		return in, compat.Validation("Give the key a name, e.g. the platform that will use it.")
	}
	if len(in.name) > 80 {
		return in, compat.Validation("Name is too long (max 80 characters).")
	}
	for _, s := range listArg(args, "scopes") {
		ok := false
		for _, known := range AllScopes {
			ok = ok || s == known
		}
		if !ok {
			return in, compat.Validation("Unknown scope %s.", s)
		}
		in.scopes = append(in.scopes, s)
	}
	if !partial && len(in.scopes) == 0 {
		return in, compat.Validation("Choose at least one permission for the key.")
	}
	for _, ip := range listArg(args, "allowed_ips") {
		if !ValidIPEntry(ip) {
			return in, compat.Validation("%s is not an IP address or CIDR range.", ip)
		}
		in.ips = append(in.ips, ip)
	}
	for _, o := range listArg(args, "allowed_origins") {
		if !ValidOrigin(o) {
			return in, compat.Validation("%s is not a website origin. Use the form https://www.example.com, without a path.", o)
		}
		in.origins = append(in.origins, strings.TrimRight(strings.ToLower(o), "/"))
	}
	in.rateLimit = args.Int("rate_limit", 0)
	if in.rateLimit == 0 && !partial {
		in.rateLimit = 60
	}
	if in.rateLimit < 0 || in.rateLimit > 6000 {
		return in, compat.Validation("Rate limit must be between 1 and 6000 requests per minute.")
	}
	if s := strings.TrimSpace(args.String("expires_at")); s != "" {
		t, err := compat.ParseDatetime(s)
		if err != nil {
			return in, compat.Validation("Expiry date is not a valid date.")
		}
		if !t.After(time.Now()) {
			return in, compat.Validation("Expiry date must be in the future.")
		}
		in.expiresAt = &t
	}
	return in, nil
}

// listArg accepts a JSON list or a comma/newline separated string.
func listArg(args compat.Args, name string) []string {
	var out []string
	switch v := args[name].(type) {
	case []any:
		for _, x := range v {
			if s := strings.TrimSpace(document.ToString(x)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (a *API) createKey(c *echo.Context, args compat.Args) (any, error) {
	in, err := parseKeyInput(args, false)
	if err != nil {
		return nil, err
	}
	full, prefix, err := NewSecret()
	if err != nil {
		return nil, err
	}
	ctx := c.Request().Context()
	if in.ips == nil {
		in.ips = []string{}
	}
	if in.origins == nil {
		in.origins = []string{}
	}
	if err := browserSafe(in.scopes, in.origins); err != nil {
		return nil, err
	}
	var id int64
	if err := a.P.Pool.QueryRow(ctx, `INSERT INTO api_keys (name, prefix, key_hash, scopes, allowed_ips, allowed_origins, rate_limit, expires_at, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, in.name, prefix, Hash(full), in.scopes, in.ips, in.origins, in.rateLimit,
		in.expiresAt, actor.From(ctx).User).Scan(&id); err != nil {
		return nil, err
	}
	a.P.Log.Info("api key created", "id", id, "prefix", prefix, "by", actor.From(ctx).User)
	// The only time the full key leaves the server.
	return map[string]any{"id": id, "prefix": prefix, "secret": full}, nil
}

func (a *API) updateKey(c *echo.Context, args compat.Args) (any, error) {
	id := int64(args.Int("id", 0))
	in, err := parseKeyInput(args, true)
	if err != nil {
		return nil, err
	}
	ctx := c.Request().Context()
	sets, vals := []string{}, []any{id}
	add := func(col string, v any) {
		vals = append(vals, v)
		sets = append(sets, col+" = $"+itoa(len(vals)))
	}
	if in.name != "" {
		add("name", in.name)
	}
	if _, ok := args["scopes"]; ok {
		if len(in.scopes) == 0 {
			return nil, compat.Validation("Choose at least one permission for the key.")
		}
		add("scopes", in.scopes)
	}
	if _, ok := args["allowed_ips"]; ok {
		if in.ips == nil {
			in.ips = []string{}
		}
		add("allowed_ips", in.ips)
	}
	if _, ok := args["allowed_origins"]; ok {
		if in.origins == nil {
			in.origins = []string{}
		}
		add("allowed_origins", in.origins)
	}
	// Check the combination the key will end up with.
	cur, err := scanKey(a.P.Pool.QueryRow(ctx, `SELECT `+keyCols+` FROM api_keys WHERE id = $1`, id))
	if err != nil {
		return nil, compat.Validation("Key not found.")
	}
	scopes, origins := cur.Scopes, cur.AllowedOrigins
	if _, ok := args["scopes"]; ok {
		scopes = in.scopes
	}
	if _, ok := args["allowed_origins"]; ok {
		origins = in.origins
	}
	if err := browserSafe(scopes, origins); err != nil {
		return nil, err
	}
	if in.rateLimit > 0 {
		add("rate_limit", in.rateLimit)
	}
	if _, ok := args["expires_at"]; ok {
		add("expires_at", in.expiresAt)
	}
	if len(sets) == 0 {
		return nil, compat.Validation("Nothing to update.")
	}
	tag, err := a.P.Pool.Exec(ctx, `UPDATE api_keys SET `+strings.Join(sets, ", ")+` WHERE id = $1 AND revoked_at IS NULL`, vals...)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, compat.Validation("Key not found or already revoked.")
	}
	return map[string]any{"ok": true}, nil
}

func (a *API) revokeKey(c *echo.Context, args compat.Args) (any, error) {
	ctx := c.Request().Context()
	reason := strings.TrimSpace(args.String("reason"))
	if reason == "" {
		reason = "Revoked by " + actor.From(ctx).User
	}
	tag, err := a.P.Pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now(), revoked_reason = $2 WHERE id = $1 AND revoked_at IS NULL`,
		int64(args.Int("id", 0)), truncate(reason, 200))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, compat.Validation("Key not found or already revoked.")
	}
	a.P.Log.Warn("api key revoked", "id", int64(args.Int("id", 0)), "by", actor.From(ctx).User, "reason", reason)
	return map[string]any{"ok": true}, nil
}

// rotateKey revokes a key and issues a replacement with the same settings.
func (a *API) rotateKey(c *echo.Context, args compat.Args) (any, error) {
	ctx := c.Request().Context()
	old, err := scanKey(a.P.Pool.QueryRow(ctx, `SELECT `+keyCols+` FROM api_keys WHERE id = $1`, int64(args.Int("id", 0))))
	if err != nil {
		return nil, compat.Validation("Key not found.")
	}
	full, prefix, err := NewSecret()
	if err != nil {
		return nil, err
	}
	var id int64
	err = a.P.Pool.QueryRow(ctx, `WITH r AS (UPDATE api_keys SET revoked_at = coalesce(revoked_at, now()),
			revoked_reason = CASE WHEN revoked_at IS NULL THEN 'Rotated' ELSE revoked_reason END WHERE id = $1)
		INSERT INTO api_keys (name, prefix, key_hash, scopes, allowed_ips, allowed_origins, rate_limit, expires_at, created_by)
		VALUES ($2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`, old.ID, old.Name, prefix, Hash(full), old.Scopes, old.AllowedIPs,
		old.AllowedOrigins, old.RateLimit, old.ExpiresAt, actor.From(ctx).User).Scan(&id)
	if err != nil {
		return nil, err
	}
	a.P.Log.Warn("api key rotated", "old", old.Prefix, "new", prefix, "by", actor.From(ctx).User)
	return map[string]any{"id": id, "prefix": prefix, "secret": full}, nil
}

// browserSafe refuses write or participant scopes on a key meant for web
// pages: anything a browser holds can be read by every visitor.
func browserSafe(scopes, origins []string) error {
	if len(origins) == 0 {
		return nil
	}
	for _, s := range scopes {
		if s != ScopeCoursesRead {
			return compat.Validation("A key used from websites (allowed origins) can only read courses. Use a separate server key for participants.")
		}
	}
	return nil
}

// ---- admin: logs ----

func (a *API) listLogs(c *echo.Context, args compat.Args) (any, error) {
	ctx := c.Request().Context()
	where, vals := []string{"true"}, []any{}
	add := func(cond string, v any) {
		vals = append(vals, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+itoa(len(vals))))
	}
	if id := int64(args.Int("key_id", 0)); id > 0 {
		add("l.key_id = ?", id)
	}
	switch o := args.String("outcome"); o {
	case "":
	case "failed":
		where = append(where, "l.outcome <> 'ok'")
	default:
		add("l.outcome = ?", o)
	}
	if ip := strings.TrimSpace(args.String("ip")); ip != "" {
		add("l.ip = ?", ip)
	}
	if q := strings.TrimSpace(args.String("q")); q != "" {
		add("(l.path ILIKE ? OR l.key_prefix ILIKE ? OR l.ip ILIKE ?)", "%"+q+"%")
	}
	limit := args.Int("limit", 0)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	start := args.Int("start", 0)
	if start < 0 {
		start = 0
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.P.Pool.QueryRow(ctx, `SELECT count(*) FROM api_request_log l WHERE `+cond, vals...).Scan(&total); err != nil {
		return nil, err
	}
	vals = append(vals, limit, start)
	rows, err := a.P.Pool.Query(ctx, `SELECT l.id, l.at, l.key_id, l.key_prefix, coalesce(k.name,''), l.method, l.path, l.status,
		l.outcome, l.ip, l.user_agent, l.duration_ms, l.error
		FROM api_request_log l LEFT JOIN api_keys k ON k.id = l.key_id WHERE `+cond+`
		ORDER BY l.at DESC, l.id DESC LIMIT $`+itoa(len(vals)-1)+` OFFSET $`+itoa(len(vals)), vals...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var (
			id, keyID                     *int64
			at                            time.Time
			prefix, keyName, method, path string
			status, dur                   int
			outcome, ip, ua, errMsg       string
		)
		if err := rows.Scan(&id, &at, &keyID, &prefix, &keyName, &method, &path, &status, &outcome, &ip, &ua, &dur, &errMsg); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "at": at, "key_id": keyID, "key_prefix": prefix, "key_name": keyName,
			"method": method, "path": path, "status": status, "outcome": outcome, "ip": ip, "user_agent": ua,
			"duration_ms": dur, "error": errMsg})
	}
	return map[string]any{"rows": out, "total": total}, rows.Err()
}

func (a *API) alertsMethod(c *echo.Context, _ compat.Args) (any, error) {
	return Alerts(c.Request().Context(), a.P)
}

// Alert is one suspicious pattern found in the last 24 hours.
type Alert struct {
	Level   string `json:"level"` // warning | danger
	Kind    string `json:"kind"`
	KeyID   *int64 `json:"key_id,omitempty"`
	Key     string `json:"key,omitempty"`
	IP      string `json:"ip,omitempty"`
	Count   int64  `json:"count"`
	Message string `json:"message"`
}

// Alerts looks for signs that a key leaked or is being guessed.
func Alerts(ctx context.Context, p *platform.Platform) ([]Alert, error) {
	out := []Alert{}
	q := func(sql string, scan func(func(...any) error) error) error {
		rows, err := p.Pool.Query(ctx, sql)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows.Scan); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	// A revoked or expired key that is still being presented: someone still has it.
	if err := q(`SELECT l.key_id, k.prefix, count(*) FROM api_request_log l JOIN api_keys k ON k.id = l.key_id
		WHERE l.at > now() - interval '24 hours' AND l.outcome IN ('revoked','expired') GROUP BY 1,2 ORDER BY 3 DESC`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.KeyID, &a.Key, &a.Count); err != nil {
				return err
			}
			a.Level, a.Kind = "danger", "revoked_key_in_use"
			a.Message = "Revoked or expired key " + a.Key + " was still used " + itoa(int(a.Count)) + " times in the last 24 hours. Whoever holds it has not stopped; check the IPs."
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	// Requests from outside the allowlist: the key is probably in the wrong hands.
	if err := q(`SELECT l.key_id, k.prefix, count(*), min(l.ip) FROM api_request_log l JOIN api_keys k ON k.id = l.key_id
		WHERE l.at > now() - interval '24 hours' AND l.outcome = 'ip_denied' GROUP BY 1,2 ORDER BY 3 DESC`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.KeyID, &a.Key, &a.Count, &a.IP); err != nil {
				return err
			}
			a.Level, a.Kind = "danger", "ip_denied"
			a.Message = "Key " + a.Key + " was used from an IP outside its allowlist (" + a.IP + ", " + itoa(int(a.Count)) + " requests). Rotate it if that IP is not yours."
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	// A key used from a website it is not meant for: probably copied into a page.
	if err := q(`SELECT l.key_id, k.prefix, count(*) FROM api_request_log l JOIN api_keys k ON k.id = l.key_id
		WHERE l.at > now() - interval '24 hours' AND l.outcome = 'origin_denied' GROUP BY 1,2 ORDER BY 3 DESC`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.KeyID, &a.Key, &a.Count); err != nil {
				return err
			}
			a.Level, a.Kind = "danger", "origin_denied"
			a.Message = "Key " + a.Key + " was used from a website it is not allowed on (" + times(a.Count) + "). If that site is not yours, the key is in someone's web page: rotate it."
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	// A key used from several IPs.
	if err := q(`SELECT l.key_id, k.prefix, count(DISTINCT l.ip) FROM api_request_log l JOIN api_keys k ON k.id = l.key_id
		WHERE l.at > now() - interval '24 hours' AND l.outcome = 'ok' AND k.revoked_at IS NULL
		GROUP BY 1,2 HAVING count(DISTINCT l.ip) >= 4 ORDER BY 3 DESC`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.KeyID, &a.Key, &a.Count); err != nil {
				return err
			}
			a.Level, a.Kind = "warning", "many_ips"
			a.Message = "Key " + a.Key + " was used from " + itoa(int(a.Count)) + " different IP addresses in 24 hours. Restrict it to known IPs or rotate it."
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	// Someone guessing keys.
	if err := q(`SELECT ip, count(*) FROM api_request_log WHERE at > now() - interval '24 hours'
		AND outcome IN ('invalid_key','missing_key') GROUP BY ip HAVING count(*) >= 20 ORDER BY 2 DESC LIMIT 5`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.IP, &a.Count); err != nil {
				return err
			}
			a.Level, a.Kind = "warning", "invalid_keys"
			a.Message = itoa(int(a.Count)) + " requests with a wrong or missing key came from " + a.IP + " in 24 hours."
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	// Keys sent in a URL end up in proxy and browser logs.
	if err := q(`SELECT l.key_id, coalesce(k.prefix,''), count(*) FROM api_request_log l LEFT JOIN api_keys k ON k.id = l.key_id
		WHERE l.at > now() - interval '24 hours' AND l.error = 'key sent in the query string' GROUP BY 1,2 ORDER BY 3 DESC`,
		func(scan func(...any) error) error {
			var a Alert
			if err := scan(&a.KeyID, &a.Key, &a.Count); err != nil {
				return err
			}
			a.Level, a.Kind = "danger", "key_in_url"
			if a.Key != "" {
				a.Message = "Key " + a.Key + " was sent in a URL (" + times(a.Count) + "). URLs end up in proxy and browser logs: rotate this key."
			} else {
				a.Message = "Something that looks like an API key was sent in a URL (" + times(a.Count) + "). It matched no key."
			}
			out = append(out, a)
			return nil
		}); err != nil {
		return nil, err
	}
	return out, nil
}

func times(n int64) string {
	if n == 1 {
		return "once"
	}
	return itoa(int(n)) + " times"
}
