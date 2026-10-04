// Package compat reproduces the Frappe HTTP wire protocol the SPA depends on.
package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"
)

// Error is a Frappe-style exception with an exc_type and HTTP status.
type Error struct {
	ExcType  string
	Status   int
	Messages []string
}

func (e *Error) Error() string {
	if len(e.Messages) == 0 {
		return e.ExcType
	}
	return e.Messages[0]
}

func newErr(excType string, status int) func(string, ...any) *Error {
	return func(format string, a ...any) *Error {
		return &Error{ExcType: excType, Status: status, Messages: []string{fmt.Sprintf(format, a...)}}
	}
}

// Constructors for the Frappe exception types used by the LMS.
var (
	Validation     = newErr("ValidationError", 417)
	Permission     = newErr("PermissionError", 403)
	NotFound       = newErr("DoesNotExistError", 404)
	Duplicate      = newErr("DuplicateEntryError", 409)
	Authentication = newErr("AuthenticationError", 401)
	LinkExists     = newErr("LinkExistsError", 417)
	Mandatory      = newErr("MandatoryError", 417)
	CSRF           = newErr("CSRFTokenError", 400)
	NotImplemented = newErr("NotImplementedError", 501)
	TooLarge       = newErr("ValidationError", 413)
	RateLimited    = newErr("SecurityException", 429)
)

// IsExc reports whether err is a *Error with the given exc_type.
func IsExc(err error, excType string) bool {
	var e *Error
	return errors.As(err, &e) && e.ExcType == excType
}

func serverMessages(msgs []string) string {
	inner := make([]string, 0, len(msgs))
	for _, m := range msgs {
		b, _ := json.Marshal(map[string]any{"message": m, "indicator": "red"})
		inner = append(inner, string(b))
	}
	b, _ := json.Marshal(inner)
	return string(b)
}

// ErrorBody builds the JSON body and status for an error.
func ErrorBody(err error, dev bool) (int, map[string]any) {
	var e *Error
	if !errors.As(err, &e) {
		body := map[string]any{
			"exc_type":         "InternalServerError",
			"_server_messages": serverMessages([]string{"Internal Server Error"}),
		}
		if dev {
			body["exception"] = err.Error()
		}
		return http.StatusInternalServerError, body
	}
	body := map[string]any{
		"exc_type":         e.ExcType,
		"exception":        e.ExcType + ": " + e.Error(),
		"_server_messages": serverMessages(e.Messages),
	}
	return e.Status, body
}

// WriteError writes a Frappe-shaped error response.
func WriteError(c *echo.Context, err error, dev bool) error {
	status, body := ErrorBody(err, dev)
	if dev && status != http.StatusUnauthorized && status < 500 {
		slog.DebugContext(c.Request().Context(), "api error", "path", c.Request().URL.Path, "status", status, "err", err)
	}
	// A 5xx hides the cause from the user; give them the id that finds it in the log.
	if status >= 500 {
		if id := c.Response().Header().Get("X-Request-ID"); id != "" {
			body["request_id"] = id
		}
	}
	return c.JSON(status, body)
}

// WriteMessage writes {"message": v}.
func WriteMessage(c *echo.Context, v any) error {
	if v == nil {
		return c.JSON(http.StatusOK, map[string]any{})
	}
	return c.JSON(http.StatusOK, map[string]any{"message": Normalize(v)})
}
