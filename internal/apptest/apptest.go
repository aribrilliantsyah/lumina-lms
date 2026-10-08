// Package apptest boots the full app against a throwaway database for HTTP tests.
//
// Usage in any domain test:
//
//	env := apptest.New(t, domain.Area{Name: "course", Register: course.Register, Mount: course.Mount})
//	env.User(t, "s@x.com", "LMS Student")          // create user with roles
//	cl := env.Login(t, "s@x.com")                   // client with session + CSRF
//	var out map[string]any
//	cl.Call(t, "lms.lms.api.get_user_info", nil, &out)   // asserts 200, decodes "message"
//	res := cl.Post("frappe.client.insert", map[string]any{"doc": ...})  // raw *Response
//	require.Equal(t, 403, res.Status); require.Equal(t, "PermissionError", res.ExcType)
//	env.Insert(t, document.Doc{...})               // sudo insert fixture
package apptest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/app"
	"lms/internal/auth"
	"lms/internal/config"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/install"
	"lms/internal/mail"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/testutil"
)

// Password used for every test user.
const Password = "Test-Passw0rd!"

// Env is a running test app.
type Env struct {
	App    *app.App
	P      *platform.Platform
	Server *httptest.Server
	Mail   *mail.Capture
	Ctx    context.Context // sudo + Administrator
}

const shell = `<!doctype html><html lang="{{ boot.lang }}"><head><title>{{ title | e }}</title></head><body><div id="app"></div><script>{% for key in boot %}window["{{ key }}"] = {{ boot[key] | tojson }};{% endfor %}</script></body></html>`

// New boots the app with the shell area plus the given areas.
func New(t *testing.T, areas ...domain.Area) *Env {
	t.Helper()
	return NewWithConfig(t, nil, areas...)
}

// NewWithConfig is New with the test config adjusted by mut (may be nil)
// before the app is built.
func NewWithConfig(t *testing.T, mut func(*config.Config), areas ...domain.Area) *Env {
	t.Helper()
	pool, reg := testutil.NewSyncedDB(t)
	cfg := config.Config{Addr: ":0", SiteName: "lms.test", LMSPath: "lms", FilesDir: t.TempDir(), Dev: true,
		DistFS: fstest.MapFS{"lms.html": {Data: []byte(shell)}}}
	if mut != nil {
		mut(&cfg)
	}
	capture := &mail.Capture{}
	a, err := app.New(cfg, pool, reg, app.Options{SyncJobs: true, Mailer: capture, Areas: areas})
	require.NoError(t, err)
	ctx := model.Sudo(actor.With(context.Background(), actor.System))
	require.NoError(t, install.Run(ctx, a.Platform.Model, "admin"))
	require.NoError(t, install.MarkSetupComplete(ctx, a.Platform.Model))
	srv := httptest.NewServer(a.Echo)
	t.Cleanup(srv.Close)
	return &Env{App: a, P: a.Platform, Server: srv, Mail: capture, Ctx: ctx}
}

// User creates an enabled user with roles and the test password.
func (e *Env) User(t *testing.T, email string, roles ...string) string {
	t.Helper()
	rs := []any{}
	for _, r := range roles {
		rs = append(rs, map[string]any{"role": r})
	}
	first := strings.SplitN(email, "@", 2)[0]
	_, err := e.P.Model.Insert(e.Ctx, document.Doc{"doctype": "User", "name": email, "email": email,
		"first_name": first, "full_name": first, "enabled": 1, "user_type": "Website User", "roles": rs})
	require.NoError(t, err)
	require.NoError(t, auth.SetPassword(e.Ctx, e.P.Pool, email, Password))
	return email
}

// Insert inserts a document bypassing permissions (as Administrator).
func (e *Env) Insert(t *testing.T, d document.Doc) document.Doc {
	t.Helper()
	out, err := e.P.Model.Insert(e.Ctx, d)
	require.NoError(t, err, "insert %s", d.Doctype())
	return out
}

// InsertAs inserts as user (sudo, but owner = user).
func (e *Env) InsertAs(t *testing.T, user string, d document.Doc) document.Doc {
	t.Helper()
	ctx := model.Sudo(actor.With(context.Background(), actor.Actor{User: user, Roles: []string{"All"}}))
	out, err := e.P.Model.Insert(ctx, d)
	require.NoError(t, err, "insert %s", d.Doctype())
	return out
}

// Get loads a document bypassing permissions.
func (e *Env) Get(t *testing.T, doctype, name string) document.Doc {
	t.Helper()
	d, err := e.P.Store.Get(e.Ctx, e.P.Pool, doctype, name)
	require.NoError(t, err)
	return d
}

// Exists reports whether a document exists.
func (e *Env) Exists(doctype, name string) bool { return e.P.Model.Exists(e.Ctx, doctype, name) }

// Client is an HTTP client with a cookie jar.
type Client struct {
	e    *Env
	http *http.Client
	CSRF string
}

// Guest returns an unauthenticated client.
func (e *Env) Guest() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{e: e, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Login logs in user (created via User) and captures the CSRF token.
func (e *Env) Login(t *testing.T, user string) *Client {
	t.Helper()
	c := e.Guest()
	form := url.Values{"usr": {user}, "pwd": {Password}}
	if user == "Administrator" {
		form.Set("pwd", "admin")
	}
	resp, err := c.http.PostForm(e.Server.URL+"/api/method/login", form)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode, string(body))
	var sid string
	for _, ck := range resp.Cookies() {
		if ck.Name == "sid" {
			sid = ck.Value
		}
	}
	require.NotEmpty(t, sid)
	require.NoError(t, e.P.Pool.QueryRow(context.Background(), "SELECT csrf_token FROM sessions WHERE sid = $1", sid).Scan(&c.CSRF))
	return c
}

// Response is a decoded API response.
type Response struct {
	Status   int
	Body     []byte
	Message  json.RawMessage
	ExcType  string
	Messages []string
}

// Decode unmarshals "message" into v.
func (r *Response) Decode(t *testing.T, v any) {
	t.Helper()
	require.NoError(t, json.Unmarshal(r.Message, v), string(r.Body))
}

func parse(resp *http.Response) *Response {
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r := &Response{Status: resp.StatusCode, Body: b}
	var env struct {
		Message json.RawMessage `json:"message"`
		ExcType string          `json:"exc_type"`
		Server  string          `json:"_server_messages"`
	}
	if json.Unmarshal(b, &env) == nil {
		r.Message, r.ExcType = env.Message, env.ExcType
		var outer []string
		if json.Unmarshal([]byte(env.Server), &outer) == nil {
			for _, o := range outer {
				var m struct {
					Message string `json:"message"`
				}
				if json.Unmarshal([]byte(o), &m) == nil {
					r.Messages = append(r.Messages, m.Message)
				}
			}
		}
	}
	return r
}

// Post calls /api/method/<method> with a JSON body.
func (c *Client) Post(method string, args map[string]any) *Response {
	b, _ := json.Marshal(args)
	req, _ := http.NewRequest(http.MethodPost, c.e.Server.URL+"/api/method/"+method, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.CSRF != "" {
		req.Header.Set("X-Frappe-CSRF-Token", c.CSRF)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &Response{Status: 0, Body: []byte(err.Error())}
	}
	return parse(resp)
}

// GetMethod calls /api/method/<method> with query args.
func (c *Client) GetMethod(method string, args map[string]string) *Response {
	q := url.Values{}
	for k, v := range args {
		q.Set(k, v)
	}
	resp, err := c.http.Get(c.e.Server.URL + "/api/method/" + method + "?" + q.Encode())
	if err != nil {
		return &Response{Body: []byte(err.Error())}
	}
	return parse(resp)
}

// Call posts and requires 200, decoding "message" into out (may be nil).
func (c *Client) Call(t *testing.T, method string, args map[string]any, out any) *Response {
	t.Helper()
	r := c.Post(method, args)
	require.Equal(t, 200, r.Status, "%s: %s", method, string(r.Body))
	if out != nil {
		r.Decode(t, out)
	}
	return r
}

// Fail posts and requires a non-200 status with excType.
func (c *Client) Fail(t *testing.T, method string, args map[string]any, excType string) *Response {
	t.Helper()
	r := c.Post(method, args)
	require.NotEqual(t, 200, r.Status, "%s unexpectedly succeeded: %s", method, string(r.Body))
	if excType != "" {
		require.Equal(t, excType, r.ExcType, "%s: %s", method, string(r.Body))
	}
	return r
}

// Upload posts a multipart file to upload_file.
func (c *Client) Upload(t *testing.T, filename string, content []byte, fields map[string]string) *Response {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	fw, _ := w.CreateFormFile("file", filename)
	_, _ = fw.Write(content)
	_ = w.Close()
	req, _ := http.NewRequest(http.MethodPost, c.e.Server.URL+"/api/method/upload_file", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Frappe-CSRF-Token", c.CSRF)
	resp, err := c.http.Do(req)
	require.NoError(t, err)
	return parse(resp)
}

// GetURL performs a GET on an arbitrary path.
func (c *Client) GetURL(path string) (*http.Response, []byte) {
	resp, err := c.http.Get(c.e.Server.URL + path)
	if err != nil {
		return nil, nil
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, b
}

// GetWithHeaders performs a GET with extra request headers.
func (c *Client) GetWithHeaders(path string, headers map[string]string) *http.Response {
	req, _ := http.NewRequest(http.MethodGet, c.e.Server.URL+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}
