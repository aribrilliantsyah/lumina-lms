package dakssso_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/config"
	"lms/internal/dakssso"
	"lms/internal/domain/all"
)

const ssoSecret = "sso-test-secret"

func ssoEnv(t *testing.T) *apptest.Env {
	t.Helper()
	return apptest.NewWithConfig(t, func(c *config.Config) {
		c.DakSSOURL = "https://dak.example/sso/lms"
		c.DakSSOSecret = ssoSecret
	}, all.Areas()...)
}

var nonceSeq int

func token(t *testing.T, email, name, sub string) string {
	t.Helper()
	nonceSeq++
	now := time.Now().Unix()
	pl := fmt.Sprintf(`{"v":1,"aud":"lms","sub":%q,"email":%q,"name":%q,"iat":%d,"exp":%d,"nonce":"%032x"}`,
		sub, email, name, now, now+60, time.Now().UnixNano()+int64(nonceSeq))
	return dakssso.Sign(pl, ssoSecret)
}

func ssoURL(tok, ret string) string {
	return "/sso/dak?" + url.Values{"token": {tok}, "return": {ret}}.Encode()
}

func cookie(resp *http.Response, name string) string {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func TestSSOCreatesNewParticipantAndLogsIn(t *testing.T) {
	env := ssoEnv(t)
	cl := env.Guest()
	resp, body := cl.GetURL(ssoURL(token(t, "Siti@Example.com", "Siti Nur Aisyah", "uuid-siti"), "/lms/courses/x"))
	require.Equal(t, http.StatusFound, resp.StatusCode, string(body))
	require.Equal(t, "/lms/courses/x", resp.Header.Get("Location"))
	require.NotEmpty(t, cookie(resp, "sid"))

	u := env.Get(t, "User", "siti@example.com")
	require.Equal(t, "siti@example.com", u.Str("email"))
	require.Equal(t, "Siti", u.Str("first_name"))
	require.Equal(t, "Nur Aisyah", u.Str("last_name"))
	require.Equal(t, "uuid-siti", u.Str("external_id"))
	var roles []string
	rows, err := env.P.Pool.Query(env.Ctx, `SELECT role FROM has_role WHERE parent = $1 AND parenttype = 'User'`, "siti@example.com")
	require.NoError(t, err)
	for rows.Next() {
		var r string
		require.NoError(t, rows.Scan(&r))
		roles = append(roles, r)
	}
	rows.Close()
	require.Contains(t, roles, "LMS Student")

	r := cl.GetMethod("lms.lms.api.get_user_info", nil)
	require.Equal(t, 200, r.Status, string(r.Body))
	var info map[string]any
	r.Decode(t, &info)
	require.Equal(t, "siti@example.com", info["name"])
}

func TestSSOLogsInExistingUser(t *testing.T) {
	env := ssoEnv(t)
	env.User(t, "old@example.com", "LMS Student")
	var before int
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM "user"`).Scan(&before))

	cl := env.Guest()
	resp, body := cl.GetURL(ssoURL(token(t, "old@example.com", "Someone Else", "uuid-old"), "/lms"))
	require.Equal(t, http.StatusFound, resp.StatusCode, string(body))
	var after int
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM "user"`).Scan(&after))
	require.Equal(t, before, after)

	r := cl.GetMethod("lms.lms.api.get_user_info", nil)
	var info map[string]any
	r.Decode(t, &info)
	require.Equal(t, "old@example.com", info["name"])
}

func TestSSOTokenReuseRejected(t *testing.T) {
	env := ssoEnv(t)
	tok := token(t, "re@example.com", "Re Use", "uuid-re")
	resp, _ := env.Guest().GetURL(ssoURL(tok, "/lms"))
	require.Equal(t, http.StatusFound, resp.StatusCode)
	resp, body := env.Guest().GetURL(ssoURL(tok, "/lms"))
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.Contains(t, string(body), "Tautan masuk tidak valid atau kedaluwarsa.")
	require.Contains(t, string(body), "/sso/dak/start")
	require.Empty(t, cookie(resp, "sid"))
}

func TestSSOInvalidTokenRejected(t *testing.T) {
	env := ssoEnv(t)
	resp, body := env.Guest().GetURL(ssoURL("garbage.token", "/lms"))
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.Contains(t, string(body), "Tautan masuk tidak valid atau kedaluwarsa.")
}

func TestSSORejectsStaffAndDisabled(t *testing.T) {
	env := ssoEnv(t)
	env.User(t, "mod@example.com", "Moderator")
	env.User(t, "off@example.com", "LMS Student")
	_, err := env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET enabled = 0 WHERE name = 'off@example.com'`)
	require.NoError(t, err)
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE "user" SET email = 'admin@example.com' WHERE name = 'Administrator'`)
	require.NoError(t, err)
	for _, email := range []string{"mod@example.com", "off@example.com", "admin@example.com"} {
		resp, body := env.Guest().GetURL(ssoURL(token(t, email, "X", "uuid"), "/lms"))
		require.Equal(t, http.StatusForbidden, resp.StatusCode, email)
		require.Contains(t, string(body), "Akun ini tidak bisa masuk lewat DAK.")
		require.Empty(t, cookie(resp, "sid"), email)
	}
}

func TestSSOUnsafeReturnFallsBackToLMS(t *testing.T) {
	env := ssoEnv(t)
	for _, ret := range []string{"//evil.com", "https://evil.com", "", "/\t/evil.com", "/\r\n/evil.com"} {
		resp, _ := env.Guest().GetURL(ssoURL(token(t, "ret@example.com", "Ret", "uuid-ret"), ret))
		require.Equal(t, http.StatusFound, resp.StatusCode)
		require.Equal(t, "/lms", resp.Header.Get("Location"), ret)
	}
}

func TestSSOStartRedirectsToDak(t *testing.T) {
	env := ssoEnv(t)
	resp, _ := env.Guest().GetURL("/sso/dak/start?redirect-to=" + url.QueryEscape("/lms/courses/a"))
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "https://dak.example/sso/lms?return="+url.QueryEscape("/lms/courses/a"), resp.Header.Get("Location"))
	resp, _ = env.Guest().GetURL("/sso/dak/start?redirect-to=" + url.QueryEscape("//evil.com"))
	require.Equal(t, "https://dak.example/sso/lms?return="+url.QueryEscape("/lms"), resp.Header.Get("Location"))
}

func TestLoginPageShowsDakButtonOnlyWhenConfigured(t *testing.T) {
	env := ssoEnv(t)
	resp, body := env.Guest().GetURL("/login?redirect-to=/lms/courses/a")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), "Masuk dengan akun DAK")
	require.Contains(t, string(body), `/sso/dak/start?redirect-to=%2Flms%2Fcourses%2Fa`)

	plain := apptest.New(t, all.Areas()...)
	resp, body = plain.Guest().GetURL("/login")
	require.Equal(t, 200, resp.StatusCode)
	require.False(t, strings.Contains(string(body), "Masuk dengan akun DAK"))
	resp, _ = plain.Guest().GetURL(ssoURL("x.y", "/lms"))
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	resp, _ = plain.Guest().GetURL("/sso/dak/start")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSSOConcurrentFirstLoginBothSucceed(t *testing.T) {
	env := ssoEnv(t)
	toks := []string{token(t, "race@example.com", "Race", "uuid-race"), token(t, "race@example.com", "Race", "uuid-race")}
	codes := make([]int, len(toks))
	var wg sync.WaitGroup
	for i, tok := range toks {
		wg.Add(1)
		go func(i int, tok string) {
			defer wg.Done()
			resp, _ := env.Guest().GetURL(ssoURL(tok, "/lms"))
			codes[i] = resp.StatusCode
		}(i, tok)
	}
	wg.Wait()
	require.Equal(t, []int{http.StatusFound, http.StatusFound}, codes)
	require.True(t, env.Exists("User", "race@example.com"))
}

func TestSSOCreateUserDuplicateFallsBackToLookup(t *testing.T) {
	env := ssoEnv(t)
	resp, _ := env.Guest().GetURL(ssoURL(token(t, "dup@example.com", "Dup", "uuid-dup"), "/lms"))
	require.Equal(t, http.StatusFound, resp.StatusCode)
	// The user now exists; creating it again must resolve to the existing one.
	name, ok, err := dakssso.CreateUserForTest(env.Ctx, env.P, dakssso.Claims{Email: "dup@example.com", Name: "Dup"})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "dup@example.com", name)
}
