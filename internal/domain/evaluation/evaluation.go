// Package evaluation — Evaluators, slots, certificate requests/evaluations, certificates, PDF (P4).
package evaluation

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerEvaluator(p)
	registerPermissions(p)
	registerCertificates(p)
	registerManualCertificates(p)
	registerCertificateDesignHooks(p)
	registerRequests(p)
	registerGoogle(p)
	registerPDF(p, f)
	return nil
}

// Mount registers the Google Calendar OAuth callback.
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {
	e.GET(oauthCallbackPath, googleCallback(p))
}
