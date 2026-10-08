package community

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/auth"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

//go:embed templates/*.html
var templatesFS embed.FS

var pages = template.Must(template.ParseFS(templatesFS, "templates/*.html"))

const (
	resetDT        = "User Password Reset"
	resetLinkTTL   = 48 * time.Hour
	minPasswordLen = 8
)

// appName is the brand name for server-rendered pages; set by Register.
var appName = func(context.Context) string { return "Lumina" }

func registerSignup(p *platform.Platform) {
	appName = func(ctx context.Context) string {
		if v := document.ToString(mustSingle(ctx, p, "Website Settings", "app_name")); v != "" {
			return v
		}
		return "Lumina"
	}
	p.Methods.Register(compat.Method{Name: "lms.lms.user.sign_up", AllowGuest: true, Handler: func(c *echo.Context, a compat.Args) (any, error) {
		return signUp(c, p, a)
	}})
	p.Methods.Register(compat.Method{Name: "frappe.core.doctype.user.user.reset_password", AllowGuest: true, Handler: func(c *echo.Context, a compat.Args) (any, error) {
		return resetPassword(c, p, a.String("user"))
	}})
}

// resetPassword ports frappe.core.doctype.user.user.reset_password: mail a
// reset link to an enabled user. The reply is the same whether or not the
// account exists, so the form cannot be used to probe for emails.
func resetPassword(c *echo.Context, p *platform.Platform, who string) (any, error) {
	ctx := model.Sudo(actor.With(common.Ctx(c), actor.System))
	who = strings.ToLower(strings.TrimSpace(who))
	const done = "Password reset instructions have been sent to your email"
	if who == "" || who == "administrator" || who == "guest" {
		return done, nil
	}
	if !common.OutgoingMailConfigured(ctx, p, nil) {
		return nil, compat.Validation("Outgoing email is not set up. Please ask your administrator to reset your password.")
	}
	users, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: []string{"name", "email", "full_name", "enabled"},
		Filters: []store.Filter{{Field: "name", Op: "=", Value: who}}, Limit: 1})
	if err == nil && len(users) == 0 {
		users, err = p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User", Fields: []string{"name", "email", "full_name", "enabled"},
			Filters: []store.Filter{{Field: "email", Op: "=", Value: who}}, Limit: 1})
	}
	if err != nil {
		return nil, err
	}
	if len(users) == 0 || !users[0].Bool("enabled") || users[0].Str("email") == "" {
		return done, nil
	}
	u := users[0]
	key, err := newResetKey(ctx, p, u.Name())
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	if err := pages.ExecuteTemplate(&b, "reset_email.html", map[string]any{"FullName": u.Str("full_name"),
		"Link": siteURL(c) + "/update-password?key=" + url.QueryEscape(key)}); err != nil {
		return nil, err
	}
	if err := p.Mail.Send(ctx, platform.Mail{To: []string{u.Str("email")}, Subject: "Password Reset", HTML: b.String()}); err != nil {
		return nil, err
	}
	return done, nil
}

// signUp ports lms/lms/user.py sign_up; returns the same [code, message] tuple.
func signUp(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := model.Sudo(actor.With(common.Ctx(c), actor.System))
	q := p.Model.DB(ctx)
	if signupDisabled(ctx, p) {
		return nil, &compat.Error{ExcType: "ValidationError", Status: 417, Messages: []string{"Sign Up is disabled"}}
	}
	email := strings.ToLower(strings.TrimSpace(a.String("email")))
	if email == "" {
		return nil, compat.Mandatory("User: Email is mandatory")
	}
	users, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: []string{"name", "enabled"},
		Filters: store.Eq(map[string]any{"email": email}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		if users[0].Bool("enabled") {
			return []any{0, "Already Registered"}, nil
		}
		return []any{0, "Registered but disabled"}, nil
	}
	limit := int64(300)
	if v, _ := p.Store.SingleValue(ctx, q, "System Settings", "max_signups_allowed_per_hour"); document.ToInt(v) > 0 {
		limit = document.ToInt(v)
	}
	recent, err := count(ctx, p, `SELECT count(*) FROM "user" WHERE creation >= now() - interval '60 minutes'`)
	if err != nil {
		return nil, err
	}
	if recent >= limit {
		return nil, compat.RateLimited("Too many users signed up recently, so the registration is disabled. Please try back in an hour")
	}
	user := document.Doc{"doctype": "User", "email": email, "first_name": html.EscapeString(a.String("full_name")),
		"verify_terms": boolInt(a.Bool("verify_terms")), "user_category": a.String("user_category"), "country": "",
		"enabled": 1, "user_type": "Website User"}
	if _, ok := p.Reg.Get("Portal Settings"); ok {
		if role := document.ToString(mustSingle(ctx, p, "Portal Settings", "default_role")); role != "" {
			user["roles"] = []any{map[string]any{"role": role}}
		}
	}
	saved, err := p.Model.Insert(ctx, user)
	if compat.IsExc(err, "DuplicateEntryError") {
		return []any{0, "Already Registered"}, nil
	}
	if err != nil {
		return nil, err
	}
	setCountryFromIP(ctx, p, saved.Name(), c.RealIP())
	if sendWelcome(ctx, p, c, saved) == nil {
		return []any{1, "Signup successful. Please check your email for verification."}, nil
	}
	return []any{2, "Signup successful. Please ask your administrator to verify your sign-up."}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func mustSingle(ctx context.Context, p *platform.Platform, doctype, field string) any {
	v, _ := p.Store.SingleValue(ctx, p.Model.DB(ctx), doctype, field)
	return v
}

func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// newResetKey stores a fresh password reset key for user and returns it (only its hash is stored).
func newResetKey(ctx context.Context, p *platform.Platform, user string) (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	key := hex.EncodeToString(b)
	_, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": resetDT, "user": user, "reset_key": hashKey(key),
		"expires_on": compat.Datetime(time.Now().Add(resetLinkTTL))})
	return key, err
}

func siteURL(c *echo.Context) string {
	r := c.Request()
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// sendWelcome emails the "set your password" link (Frappe's send_welcome_mail_to_user).
func sendWelcome(ctx context.Context, p *platform.Platform, c *echo.Context, user document.Doc) error {
	key, err := newResetKey(ctx, p, user.Name())
	if err != nil {
		return err
	}
	link := siteURL(c) + "/update-password?key=" + url.QueryEscape(key)
	site := document.ToString(mustSingle(ctx, p, "Website Settings", "app_name"))
	if site == "" {
		site = "Lumina"
	}
	var b strings.Builder
	if err := pages.ExecuteTemplate(&b, "welcome_email.html", map[string]any{"FullName": user.Str("full_name"), "Site": site, "Link": link}); err != nil {
		return err
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{user.Str("email")}, Subject: "Welcome to " + site, HTML: b.String()})
}

// setCountryFromIP ports set_country_from_ip / get_country_code (ip-api.com lookup).
func setCountryFromIP(ctx context.Context, p *platform.Platform, user, ip string) {
	if ip == "" || user == "" {
		return
	}
	if addr := net.ParseIP(ip); addr == nil || addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() {
		return
	}
	if _, ok := p.Reg.Get("Country"); !ok {
		return
	}
	cl := http.Client{Timeout: 3 * time.Second}
	resp, err := cl.Get("http://ip-api.com/json/" + url.PathEscape(ip))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var data struct {
		Status      string `json:"status"`
		CountryCode string `json:"countryCode"`
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil || data.Status == "fail" || data.CountryCode == "" {
		return
	}
	q := p.Model.DB(ctx)
	rows, _ := p.Store.List(ctx, q, store.ListQuery{Doctype: "Country", Fields: []string{"name"},
		Filters: []store.Filter{{Field: "code", Op: "=", Value: strings.ToLower(data.CountryCode)}}, Limit: 1})
	if len(rows) > 0 {
		_ = p.Store.SetValue(ctx, q, "User", user, document.Doc{"country": rows[0].Name()})
	}
}

// ---- pages ----

func mountPages(p *platform.Platform, e *echo.Echo) {
	e.GET("/update-password", func(c *echo.Context) error { return updatePasswordPage(c, p, "") })
	e.POST("/update-password", func(c *echo.Context) error { return updatePassword(c, p) })
	e.GET("/signup", func(c *echo.Context) error { return signupPage(c, p) })
	e.GET("/forgot-password", func(c *echo.Context) error {
		return render(c, http.StatusOK, "forgot_password.html", map[string]any{"LMSPath": common.LMSRoute(p, "")})
	})
}

func render(c *echo.Context, status int, name string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	if _, ok := data["AppName"]; !ok {
		data["AppName"] = appName(common.Ctx(c))
	}
	var b strings.Builder
	if err := pages.ExecuteTemplate(&b, name, data); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.HTML(status, b.String())
}

// resetUser resolves an unexpired key to its user ("" when invalid).
func resetUser(ctx context.Context, p *platform.Platform, key string) string {
	if key == "" {
		return ""
	}
	rows, _ := p.Store.List(ctx, p.Pool, store.ListQuery{Doctype: resetDT, Fields: []string{"user"},
		Filters: []store.Filter{{Field: "reset_key", Op: "=", Value: hashKey(key)}, {Field: "expires_on", Op: ">", Value: compat.Datetime(time.Now())}},
		Limit:   1})
	if len(rows) == 0 {
		return ""
	}
	return rows[0].Str("user")
}

func updatePasswordPage(c *echo.Context, p *platform.Platform, errMsg string) error {
	key := c.QueryParam("key")
	if key == "" {
		key = c.FormValue("key")
	}
	user := resetUser(common.Ctx(c), p, key)
	data := map[string]any{"Key": key, "Error": errMsg, "Valid": user != ""}
	status := http.StatusOK
	if user == "" {
		status = http.StatusBadRequest
	}
	if errMsg != "" {
		status = http.StatusExpectationFailed
	}
	return render(c, status, "update_password.html", data)
}

func updatePassword(c *echo.Context, p *platform.Platform) error {
	ctx := common.Ctx(c)
	key := c.FormValue("key")
	user := resetUser(ctx, p, key)
	if user == "" {
		return updatePasswordPage(c, p, "")
	}
	pwd, confirm := c.FormValue("new_password"), c.FormValue("confirm_password")
	switch {
	case len([]rune(pwd)) < minPasswordLen:
		return updatePasswordPage(c, p, fmt.Sprintf("Password must be at least %d characters.", minPasswordLen))
	case pwd != confirm:
		return updatePasswordPage(c, p, "Passwords do not match.")
	}
	err := p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := auth.SetPassword(ctx, tx, user, pwd); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM user_password_reset WHERE "user" = $1`, user)
		return err
	})
	if err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, "/login")
}

// signupDisabled: LMS_SIGNUP_DISABLED=1 forces sign-up off whatever the
// Website Settings disable_signup value is.
func signupDisabled(ctx context.Context, p *platform.Platform) bool {
	return p.Cfg.SignupDisabled || compat.Truthy(mustSingle(ctx, p, "Website Settings", "disable_signup"))
}

// signupPage renders the port of lms/templates/signup-form.html.
func signupPage(c *echo.Context, p *platform.Platform) error {
	ctx := common.Ctx(c)
	if !actor.From(ctx).IsGuest() {
		return c.Redirect(http.StatusFound, common.LMSRoute(p, ""))
	}
	return render(c, http.StatusOK, "signup.html", signupData(ctx, p))
}

func signupData(ctx context.Context, p *platform.Platform) map[string]any {
	return map[string]any{
		"Disabled":            signupDisabled(ctx, p),
		"UserCategory":        common.SettingBool(ctx, p, "user_category"),
		"CustomSignupContent": document.ToString(common.Setting(ctx, p, "custom_signup_content")),
		"LMSPath":             common.LMSRoute(p, ""),
	}
}

// SendInvite emails a "set your password" link to an existing user; used by
// the participant API. It reports false when no outgoing mail is configured.
func SendInvite(ctx context.Context, p *platform.Platform, c *echo.Context, user string) (bool, error) {
	ctx = model.Sudo(actor.With(ctx, actor.System))
	if !common.OutgoingMailConfigured(ctx, p, nil) {
		return false, nil
	}
	doc, err := p.Store.Get(ctx, p.Model.DB(ctx), "User", user)
	if err != nil {
		return false, err
	}
	if err := sendWelcome(ctx, p, c, doc); err != nil {
		return false, err
	}
	return true, nil
}
