package app

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
)

func asHTTPError(err error, target **echo.HTTPError) bool { return errors.As(err, target) }

// logFailures logs every API call that does not answer 2xx/3xx, so broken
// endpoints show up in the server log while clicking through the SPA.
func logFailures(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		start := time.Now()
		err := next(c)
		path := c.Request().URL.Path
		if !strings.HasPrefix(path, "/api/") {
			return err
		}
		status := 0
		if r, _ := echo.UnwrapResponse(c.Response()); r != nil {
			status = r.Status
		}
		if status >= 400 || err != nil {
			slog.Warn("api failure", "method", c.Request().Method, "path", path, "status", status,
				"user", actor.From(c.Request().Context()).User, "took", time.Since(start), "err", err)
		}
		return err
	}
}
