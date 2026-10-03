package app

import (
	"errors"

	"github.com/labstack/echo/v5"
)

func asHTTPError(err error, target **echo.HTTPError) bool { return errors.As(err, target) }
