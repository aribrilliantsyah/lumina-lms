package setup_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/auth"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/site"
	"lms/internal/install"
	"lms/internal/setup"
)

// freshEnv boots the app as a brand-new install: the wizard is still open.
func freshEnv(t *testing.T) *apptest.Env {
	env := apptest.New(t,
		domain.Area{Name: "site", Register: site.Register, Mount: site.Mount},
		domain.Area{Name: "setup", Register: setup.Register, Mount: setup.Mount})
	_, err := env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "System Settings", "System Settings",
		document.Doc{"setup_complete": 0})
	require.NoError(t, err)
	return env
}

func client(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func form(t *testing.T, fields map[string]string, logoName string, logo []byte) (io.Reader, string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		require.NoError(t, w.WriteField(k, v))
	}
	if logoName != "" {
		fw, err := w.CreateFormFile("logo", logoName)
		require.NoError(t, err)
		_, _ = fw.Write(logo)
	}
	require.NoError(t, w.Close())
	return &b, w.FormDataContentType()
}

func valid() map[string]string {
	return map[string]string{"full_name": "Ari Ardiansyah", "email": "Ari@Example.com", "username": "ari.a",
		"password": "rahasia123", "password_confirm": "rahasia123", "org_name": "Akademi Nusantara",
		"time_zone": "Asia/Jakarta", "contact_email": "info@example.com"}
}

func post(t *testing.T, c *http.Client, base string, fields map[string]string, logoName string, logo []byte) (*http.Response, string) {
	body, ct := form(t, fields, logoName, logo)
	resp, err := c.Post(base+"/api/setup", ct, body)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// 1x1 transparent PNG.
var png1 = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

func TestFirstRunWizard(t *testing.T) {
	env := freshEnv(t)
	base := env.Server.URL
	c := client(t)

	// Every page sends a fresh site to /setup; the API says so too.
	for _, p := range []string{"/", "/lms", "/login", "/catalog"} {
		resp, err := c.Get(base + p)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusFound, resp.StatusCode, p)
		require.Equal(t, "/setup", resp.Header.Get("Location"), p)
	}
	resp, err := c.Get(base + "/api/method/lms.lms.api.get_branding")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	resp, err = c.Get(base + "/setup")
	require.NoError(t, err)
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(page), "Create the administrator account")
	require.NotContains(t, strings.ToLower(string(page)), "frappe")

	// Validation errors name the field.
	bad := valid()
	bad["password_confirm"] = "different1"
	r, body := post(t, c, base, bad, "", nil)
	require.Equal(t, 422, r.StatusCode)
	require.Contains(t, body, `"field":"password_confirm"`)
	bad = valid()
	bad["username"] = "Administrator"
	r, body = post(t, c, base, bad, "", nil)
	require.Equal(t, 422, r.StatusCode)
	require.Contains(t, body, `"field":"username"`)
	bad = valid()
	bad["username"] = "ari"
	r, body = post(t, c, base, bad, "", nil)
	require.Equal(t, 422, r.StatusCode, "usernames under 4 characters are refused")
	r, body = post(t, c, base, valid(), "logo.png", []byte("<html>not a png</html>"))
	require.Equal(t, 422, r.StatusCode, body)
	require.Contains(t, body, `"field":"logo"`)

	// Success: admin created with full roles, organisation branded, signed in.
	r, body = post(t, c, base, valid(), "logo.png", png1)
	require.Equal(t, 200, r.StatusCode, body)
	require.Contains(t, body, `"redirect":"/lms"`)

	ok, err := auth.CheckPassword(env.Ctx, env.P.Pool, "ari@example.com", "rahasia123")
	require.NoError(t, err)
	require.True(t, ok)
	roles, err := auth.Roles(env.Ctx, env.P.Pool, "ari@example.com")
	require.NoError(t, err)
	require.Subset(t, roles, []string{"System Manager", "Moderator", "Course Creator", "Batch Evaluator"})
	ws, err := env.P.Store.GetSingle(env.Ctx, env.P.Pool, "Website Settings")
	require.NoError(t, err)
	require.Equal(t, "Akademi Nusantara", ws.Str("app_name"))
	require.True(t, strings.HasPrefix(ws.Str("banner_image"), "/files/logo"), ws.Str("banner_image"))
	require.Equal(t, ws.Str("banner_image"), ws.Str("favicon"), "a square logo doubles as favicon")
	tz, _ := env.P.Store.SingleValue(env.Ctx, env.P.Pool, "System Settings", "time_zone")
	require.Equal(t, "Asia/Jakarta", tz)
	require.True(t, install.SetupComplete(env.Ctx, env.P.Model))

	u, _ := url.Parse(base)
	var sid string
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == "sid" {
			sid = ck.Value
		}
	}
	require.NotEmpty(t, sid, "the new administrator is signed in")

	// Login by username works too.
	name, found := env.P.Auth.ResolveLogin(env.Ctx, "ari.a")
	require.True(t, found)
	require.Equal(t, "ari@example.com", name)

	// The wizard is closed for good.
	r, _ = post(t, client(t), base, valid(), "", nil)
	require.Equal(t, http.StatusConflict, r.StatusCode)
	resp, err = client(t).Get(base + "/setup")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, "/login", resp.Header.Get("Location"))
	resp, err = client(t).Get(base + "/")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, "/lms/courses", resp.Header.Get("Location"), "after setup the root opens the course list")
	ws, _ = env.P.Store.GetSingle(env.Ctx, env.P.Pool, "Website Settings")
	require.Equal(t, "Akademi Nusantara", ws.Str("app_name"))
}

func TestExistingSitesSkipTheWizard(t *testing.T) {
	env := freshEnv(t)
	env.User(t, "lama@example.com", "LMS Student")
	require.NoError(t, install.Run(env.Ctx, env.P.Model, ""))
	require.True(t, install.SetupComplete(env.Ctx, env.P.Model))
}
