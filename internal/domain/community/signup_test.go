package community_test

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
)

func TestSignUpAndSetPassword(t *testing.T) {
	env := newEnv(t)
	g := env.Guest()
	var out []any
	g.Call(t, "lms.lms.user.sign_up", map[string]any{"email": "New@X.com", "full_name": "New <b>User</b>", "verify_terms": 1, "user_category": "Student"}, &out)
	require.Equal(t, []any{float64(1), "Signup successful. Please check your email for verification."}, out)
	u := env.Get(t, "User", "new@x.com")
	require.Equal(t, "New &lt;b&gt;User&lt;/b&gt;", u.Str("first_name"))
	require.Equal(t, "Student", u.Str("user_category"))

	g.Call(t, "lms.lms.user.sign_up", map[string]any{"email": "new@x.com", "full_name": "Again", "verify_terms": 0, "user_category": ""}, &out)
	require.Equal(t, []any{float64(0), "Already Registered"}, out)
	_, err := env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET enabled = 0 WHERE name = 'new@x.com'`)
	require.NoError(t, err)
	g.Call(t, "lms.lms.user.sign_up", map[string]any{"email": "new@x.com", "full_name": "Again", "verify_terms": 0, "user_category": ""}, &out)
	require.Equal(t, []any{float64(0), "Registered but disabled"}, out)
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET enabled = 1 WHERE name = 'new@x.com'`)
	require.NoError(t, err)

	// the welcome email carries a one-time set-password link
	require.NotEmpty(t, env.Mail.Sent)
	last := env.Mail.Sent[len(env.Mail.Sent)-1]
	require.Equal(t, []string{"new@x.com"}, last.To)
	m := regexp.MustCompile(`/update-password\?key=([0-9a-f]+)`).FindStringSubmatch(last.HTML)
	require.Len(t, m, 2)
	key := m[1]

	resp, body := g.GetURL("/update-password?key=" + key)
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "new_password")
	resp, _ = g.GetURL("/update-password?key=bogus")
	require.Equal(t, 400, resp.StatusCode)

	post := func(form url.Values) *http.Response {
		cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		r, err := cl.PostForm(env.Server.URL+"/update-password", form)
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r
	}
	require.Equal(t, 417, post(url.Values{"key": {key}, "new_password": {"short"}, "confirm_password": {"short"}}).StatusCode)
	require.Equal(t, 417, post(url.Values{"key": {key}, "new_password": {"Long-enough-1"}, "confirm_password": {"different-1"}}).StatusCode)
	r := post(url.Values{"key": {key}, "new_password": {"Test-Passw0rd!"}, "confirm_password": {"Test-Passw0rd!"}})
	require.Equal(t, 303, r.StatusCode)
	require.Equal(t, "/login", r.Header.Get("Location"))
	env.Login(t, "new@x.com") // apptest.Password
	// the key is single use
	require.Equal(t, 400, post(url.Values{"key": {key}, "new_password": {"Test-Passw0rd!"}, "confirm_password": {"Test-Passw0rd!"}}).StatusCode)

	// signup disabled
	_, err = env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "Website Settings", "Website Settings", document.Doc{"disable_signup": 1})
	require.NoError(t, err)
	g.Fail(t, "lms.lms.user.sign_up", map[string]any{"email": "late@x.com", "full_name": "Late", "verify_terms": 0, "user_category": ""}, "ValidationError")
}

// Port of lms/tests/test_signup_form.py (the form is served by /signup here).
func TestSignupForm(t *testing.T) {
	env := newEnv(t)
	g := env.Guest()
	page := func() string {
		resp, body := g.GetURL("/signup")
		require.Equal(t, 200, resp.StatusCode)
		return string(body)
	}
	html := page()
	require.Contains(t, html, "login-error-banner")
	require.Contains(t, html, "login-success-banner")
	require.Contains(t, html, `class="es-button w-full btn-signup"`)
	require.Contains(t, html, "signup-form")
	require.NotContains(t, html, "form-signup")
	require.Contains(t, html, "You are already registered.")
	require.Contains(t, html, `href="/login"`)
	require.NotContains(t, html, `id="user_category"`)
	require.NotContains(t, html, `id="signup-terms"`)
	require.Contains(t, html, "const reveal_banner = ")
	require.Equal(t, 2, strings.Count(html, `width="16" height="16" style="fill: none"`))

	adm := env.Login(t, "Administrator")
	adm.Call(t, "frappe.client.set_value", map[string]any{"doctype": "LMS Settings", "name": "LMS Settings",
		"fieldname": map[string]any{"user_category": 1, "custom_signup_content": "I agree to the terms"}}, nil)
	html = page()
	require.Contains(t, html, `id="user_category"`)
	require.Contains(t, html, `id="signup-terms"`)
	require.Contains(t, html, "I agree to the terms")
}
