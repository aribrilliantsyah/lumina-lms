package logging

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
)

func TestRotatesDailyAndArchivesAfterAMonth(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local)
	r := &Rotator{dir: dir, name: "lumina", archiveAfter: 30 * 24 * time.Hour, keepArchive: 365 * 24 * time.Hour,
		now: func() time.Time { return now }}
	require.NoError(t, r.open())

	_, _ = r.Write([]byte("day one\n"))
	now = now.Add(24 * time.Hour) // 2 Oct: first write rotates
	_, _ = r.Write([]byte("day two\n"))
	r.archiving.Wait()

	b, err := os.ReadFile(filepath.Join(dir, "lumina-2026-10-01.log"))
	require.NoError(t, err)
	require.Equal(t, "day one\n", string(b))
	b, _ = os.ReadFile(filepath.Join(dir, "lumina.log"))
	require.Equal(t, "day two\n", string(b))

	// 35 days later the 1 Oct file is archived as gzip, under its month.
	now = now.Add(35 * 24 * time.Hour)
	require.NoError(t, r.Archive())
	_, err = os.Stat(filepath.Join(dir, "lumina-2026-10-01.log"))
	require.True(t, os.IsNotExist(err))
	gz := filepath.Join(dir, "archive", "2026-10", "lumina-2026-10-01.log.gz")
	f, err := os.Open(gz)
	require.NoError(t, err)
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	got, _ := io.ReadAll(zr)
	f.Close()
	require.Equal(t, "day one\n", string(got))

	// Archives past the keep window go.
	now = now.Add(400 * 24 * time.Hour)
	require.NoError(t, r.Archive())
	_, err = os.Stat(filepath.Join(dir, "archive", "2026-10"))
	require.True(t, os.IsNotExist(err))
	require.NoError(t, r.Close())
}

func TestStaleFileFromAnEarlierDayIsRotatedOnStart(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "lumina.log")
	require.NoError(t, os.WriteFile(cur, []byte("old\n"), 0o640))
	old := time.Date(2026, 9, 30, 23, 0, 0, 0, time.Local)
	require.NoError(t, os.Chtimes(cur, old, old))
	r := &Rotator{dir: dir, name: "lumina", archiveAfter: 30 * 24 * time.Hour,
		now: func() time.Time { return time.Date(2026, 10, 1, 8, 0, 0, 0, time.Local) }}
	require.NoError(t, r.open())
	defer r.Close()
	b, err := os.ReadFile(filepath.Join(dir, "lumina-2026-09-30.log"))
	require.NoError(t, err)
	require.Equal(t, "old\n", string(b))
}

func TestJSONLinesCarryTraceFields(t *testing.T) {
	dir := t.TempDir()
	var console bytes.Buffer
	_, closeLog, err := Setup(Options{Dir: dir, Console: &console})
	require.NoError(t, err)
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	ctx := WithRequestID(context.Background(), "abc123def456")
	ctx = actor.With(ctx, actor.Actor{User: "ari@lumina.local"})
	slog.ErrorContext(ctx, "method failed", "api_method", "lms.x", "err", errors.New("boom"),
		"password", "hunter2", "api_key", "lmk_secret", "took", 1500*time.Microsecond)
	require.NoError(t, closeLog())

	b, err := os.ReadFile(filepath.Join(dir, "lumina.log"))
	require.NoError(t, err)
	var line map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(b), &line), string(b))
	require.Equal(t, "ERROR", line["level"])
	require.Equal(t, "method failed", line["msg"])
	require.Equal(t, "abc123def456", line["request_id"])
	require.Equal(t, "ari@lumina.local", line["user"])
	require.Equal(t, "boom", line["err"])
	require.Equal(t, "[redacted]", line["password"])
	require.Equal(t, "[redacted]", line["api_key"])
	require.EqualValues(t, 1.5, line["took_ms"])
	src := line["source"].(map[string]any)
	require.Equal(t, "logging_test.go", filepath.Base(src["file"].(string)))
	require.NotZero(t, src["line"])
	require.Contains(t, src["function"], "TestJSONLinesCarryTraceFields")
	_, err = time.Parse("2006-01-02T15:04:05.000Z07:00", line["time"].(string))
	require.NoError(t, err)
	require.NotContains(t, string(b), "hunter2")

	// Console stays readable text and is redacted too.
	require.Contains(t, console.String(), "request_id=abc123def456")
	require.NotContains(t, console.String(), "hunter2")
}

func TestRequestIDValidation(t *testing.T) {
	require.True(t, ValidRequestID("5f2c9a1e0b7d4c36"))
	require.True(t, ValidRequestID("req-2026.10_04"))
	require.False(t, ValidRequestID("short"))
	require.False(t, ValidRequestID("bad id\nINFO fake"))
	require.False(t, ValidRequestID(strings.Repeat("a", 65)))
	require.Len(t, NewRequestID(), 16)
}
