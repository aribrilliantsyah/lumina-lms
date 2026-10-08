package community_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/config"
	"lms/internal/document"
	"lms/internal/domain/all"
)

func envSignup(t *testing.T, disabled bool) *apptest.Env {
	t.Helper()
	env := apptest.NewWithConfig(t, func(c *config.Config) { c.SignupDisabled = disabled }, all.Areas()...)
	// The in-app setting says sign-up is open; only the env may close it.
	_, err := env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "Website Settings", "Website Settings", document.Doc{"disable_signup": 0})
	require.NoError(t, err)
	_, err = env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "LMS Settings", "LMS Settings", document.Doc{"disable_signup": 0})
	require.NoError(t, err)
	return env
}

func TestSignupDisabledByEnvOverridesSetting(t *testing.T) {
	env := envSignup(t, true)
	g := env.Guest()

	r := g.Fail(t, "lms.lms.user.sign_up", map[string]any{"email": "late@x.com", "full_name": "Late", "verify_terms": 0, "user_category": ""}, "ValidationError")
	require.Equal(t, 417, r.Status)
	require.Contains(t, r.Messages, "Sign Up is disabled")
	require.False(t, env.Exists("User", "late@x.com"))

	resp, body := g.GetURL("/signup")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "Sign Up is disabled")
	require.NotContains(t, string(body), "signup_email")

	resp, body = g.GetURL("/login")
	require.Equal(t, 200, resp.StatusCode)
	require.NotContains(t, string(body), `href="/signup"`)

	resp, body = g.GetURL("/docs") // public site layout header
	require.Equal(t, 200, resp.StatusCode)
	require.NotContains(t, string(body), `href="/signup"`)
	resp, body = g.GetURL("/lms")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), `window["signup_disabled"] = true;`)
}

func TestSignupOpenWhenEnvOff(t *testing.T) {
	env := envSignup(t, false)
	g := env.Guest()

	resp, body := g.GetURL("/login")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), `href="/signup"`)

	resp, body = g.GetURL("/signup")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "signup_email")

	var out []any
	g.Call(t, "lms.lms.user.sign_up", map[string]any{"email": "open@x.com", "full_name": "Open", "verify_terms": 1, "user_category": ""}, &out)
	require.Equal(t, float64(1), out[0])
	require.True(t, env.Exists("User", "open@x.com"))
}

func TestLoginHidesSignupWhenOnlyLMSSettingsDisables(t *testing.T) {
	env := envSignup(t, false)
	_, err := env.P.Store.Update(env.Ctx, env.P.Pool, actor.System, "LMS Settings", "LMS Settings", document.Doc{"disable_signup": 1})
	require.NoError(t, err)
	g := env.Guest()
	resp, body := g.GetURL("/login")
	require.Equal(t, 200, resp.StatusCode)
	require.NotContains(t, string(body), `href="/signup"`)
	resp, body = g.GetURL("/docs") // site layout: same condition
	require.Equal(t, 200, resp.StatusCode)
	require.NotContains(t, string(body), `href="/signup"`)
}
