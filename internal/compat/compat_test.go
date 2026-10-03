package compat_test

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"lms/internal/compat"
)

func TestErrorBody(t *testing.T) {
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest("POST", "/", nil), rec)
	_ = compat.WriteError(c, compat.Permission("Not permitted: %s", "LMS Course"), false)
	require.Equal(t, 403, rec.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "PermissionError", body["exc_type"])
	var msgs []string
	require.NoError(t, json.Unmarshal([]byte(body["_server_messages"].(string)), &msgs))
	var first map[string]any
	require.NoError(t, json.Unmarshal([]byte(msgs[0]), &first))
	require.Equal(t, "Not permitted: LMS Course", first["message"])
}

func TestUnknownErrorIs500(t *testing.T) {
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest("POST", "/", nil), rec)
	_ = compat.WriteError(c, errors.New("boom"), false)
	require.Equal(t, 500, rec.Code)
	require.NotContains(t, rec.Body.String(), "boom")
	require.Contains(t, rec.Body.String(), "InternalServerError")
}

func TestDatetimeEncoding(t *testing.T) {
	b, _ := json.Marshal(compat.Datetime(time.Date(2026, 10, 2, 9, 5, 7, 0, time.UTC)))
	require.Equal(t, `"2026-10-02 09:05:07"`, string(b))
	b, _ = json.Marshal(compat.Datetime(time.Date(2026, 10, 2, 9, 5, 7, 123456000, time.UTC)))
	require.Equal(t, `"2026-10-02 09:05:07.123456"`, string(b))
	b, _ = json.Marshal(compat.Date(time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)))
	require.Equal(t, `"2026-10-02"`, string(b))
	b, _ = json.Marshal(compat.Time(9*time.Hour + 30*time.Minute))
	require.Equal(t, `"09:30:00"`, string(b))
}

func TestParseArgsMergesQueryAndJSON(t *testing.T) {
	req := httptest.NewRequest("POST", "/x?doctype=A&limit=5", strings.NewReader(`{"doctype":"B","filters":"{\"a\":1}"}`))
	req.Header.Set("Content-Type", "application/json")
	c := echo.New().NewContext(req, httptest.NewRecorder())
	a, err := compat.ParseArgs(c)
	require.NoError(t, err)
	require.Equal(t, "B", a.String("doctype"))
	require.Equal(t, 5, a.Int("limit", 0))
	var f map[string]int
	require.NoError(t, a.JSON("filters", &f))
	require.Equal(t, 1, f["a"])
}

func TestParseArgsForm(t *testing.T) {
	req := httptest.NewRequest("POST", "/x", strings.NewReader("usr=a&pwd=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := echo.New().NewContext(req, httptest.NewRecorder())
	a, err := compat.ParseArgs(c)
	require.NoError(t, err)
	require.Equal(t, "a", a.String("usr"))
	require.Equal(t, "b", a.String("pwd"))
}
