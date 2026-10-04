package extapi

import (
	_ "embed"
	"net/http"

	"github.com/labstack/echo/v5"
)

//go:embed openapi.json
var openapiJSON []byte

// OpenAPI returns the embedded spec.
func OpenAPI() []byte { return openapiJSON }

func (a *API) openapi(c *echo.Context) error {
	return c.Blob(http.StatusOK, "application/json", openapiJSON)
}
