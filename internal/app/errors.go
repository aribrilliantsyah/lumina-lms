package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/logging"
)

func asHTTPError(err error, target **echo.HTTPError) bool { return errors.As(err, target) }

// requestID gives every request an id: taken from a trusted-looking
// X-Request-ID (set by a proxy) or generated. It is on the context, so every
// slog call made with that context carries it, and in the response header, so
// a user or the browser console can quote it.
func requestID(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		req := c.Request()
		id := req.Header.Get("X-Request-ID")
		if !logging.ValidRequestID(id) {
			id = logging.NewRequestID()
		}
		c.Response().Header().Set("X-Request-ID", id)
		c.SetRequest(req.WithContext(logging.WithRequestID(req.Context(), id)))
		return next(c)
	}
}

// recoverPanics turns a panic into a 500 and logs it with the stack, so the
// line that blew up is in the log instead of only on a dead console.
func recoverPanics(dev bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) (err error) {
			defer func() {
				r := recover()
				if r == nil || r == http.ErrAbortHandler {
					if r != nil {
						panic(r)
					}
					return
				}
				req := c.Request()
				slog.ErrorContext(req.Context(), "panic",
					"http_method", req.Method, "path", req.URL.Path,
					"panic", fmt.Sprint(r), "stack", logging.Stack(2))
				err = compat.WriteError(c, fmt.Errorf("panic: %v", r), dev)
			}()
			return next(c)
		}
	}
}

// accessLog writes one line per API call: method, path, status, duration,
// size, client IP. Failures are WARN (4xx) or ERROR (5xx) and carry the
// error, so a broken endpoint is one grep away. Static assets are skipped.
func accessLog(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		start := time.Now()
		err := next(c)
		req := c.Request()
		path := req.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			return err
		}
		status, size := 0, int64(0)
		if r, _ := echo.UnwrapResponse(c.Response()); r != nil {
			status, size = r.Status, r.Size
		}
		var he *echo.HTTPError
		if err != nil && status < 400 {
			status = http.StatusInternalServerError
			if errors.As(err, &he) {
				status = he.Code
			}
		}
		lvl := slog.LevelInfo
		msg := "request"
		switch {
		case status >= 500:
			lvl, msg = slog.LevelError, "request failed"
		case status >= 400:
			lvl, msg = slog.LevelWarn, "request rejected"
		}
		attrs := []any{
			"http_method", req.Method, "path", path, "status", status,
			"duration", time.Since(start), "bytes", size, "ip", c.RealIP(),
		}
		if name := c.Param("name"); name != "" && strings.HasPrefix(path, "/api/method/") {
			attrs = append(attrs, "api_method", name)
		}
		if err != nil {
			attrs = append(attrs, "err", err)
		}
		if ua := req.UserAgent(); lvl > slog.LevelInfo && ua != "" {
			attrs = append(attrs, "user_agent", truncate(ua, 200))
		}
		slog.Log(req.Context(), lvl, msg, attrs...)
		return err
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
