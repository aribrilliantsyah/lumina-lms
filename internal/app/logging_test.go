package app_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/compat"
	"lms/internal/domain"
	"lms/internal/files"
	"lms/internal/logging"
	"lms/internal/platform"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) lines() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(s.b.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// A failing method is logged with the request id that the client also gets,
// so "it broke, request id X" leads straight to the cause and the code line.
func TestRequestIDTiesTheResponseToTheLog(t *testing.T) {
	buf := &syncBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logging.Wrap(slog.NewJSONHandler(buf, &slog.HandlerOptions{AddSource: true}))))
	t.Cleanup(func() { slog.SetDefault(prev) })

	boom := domain.Area{Name: "boom", Register: func(p *platform.Platform, _ *files.Files) error {
		p.Methods.AddGuest("test.boom", func(*echo.Context, compat.Args) (any, error) {
			return nil, errors.New("database is on fire")
		})
		p.Methods.AddGuest("test.panic", func(*echo.Context, compat.Args) (any, error) {
			var m map[string]int
			m["x"] = 1 // nil map write
			return nil, nil
		})
		return nil
	}}
	env := apptest.New(t, boom)
	g := env.Guest()

	resp, body := g.GetURL("/api/method/test.boom")
	require.Equal(t, 500, resp.StatusCode)
	id := resp.Header.Get("X-Request-ID")
	require.Len(t, id, 16)
	var out map[string]any
	require.NoError(t, json.Unmarshal(body, &out))
	require.Equal(t, id, out["request_id"], "the user can quote it")

	resp, body = g.GetURL("/api/method/test.panic")
	require.Equal(t, 500, resp.StatusCode, string(body))
	pid := resp.Header.Get("X-Request-ID")

	var failed, access, panicked map[string]any
	for _, l := range buf.lines() {
		switch {
		case l["msg"] == "method failed" && l["request_id"] == id:
			failed = l
		case l["msg"] == "request failed" && l["request_id"] == id:
			access = l
		case l["msg"] == "panic" && l["request_id"] == pid:
			panicked = l
		}
	}
	require.NotNil(t, failed, "method failure logged with the request id")
	require.Equal(t, "database is on fire", failed["err"])
	require.Equal(t, "test.boom", failed["api_method"])
	require.NotNil(t, failed["source"])
	require.NotNil(t, access, "access line logged")
	require.EqualValues(t, 500, access["status"])
	require.NotNil(t, panicked, "panic logged")
	require.Contains(t, panicked["stack"], "app_test.TestRequestIDTiesTheResponseToTheLog")

	// A proxy-supplied id is kept; a hostile one is replaced.
	req := map[string]string{"X-Request-ID": "edge-abc-12345"}
	resp = g.GetWithHeaders("/api/method/test.boom", req)
	require.Equal(t, "edge-abc-12345", resp.Header.Get("X-Request-ID"))
	hostile := `x" level=ERROR msg="fake`
	resp = g.GetWithHeaders("/api/method/test.boom", map[string]string{"X-Request-ID": hostile})
	require.NotEqual(t, hostile, resp.Header.Get("X-Request-ID"))
	require.Len(t, resp.Header.Get("X-Request-ID"), 16)
}
