// Package admin — Settings surfaces: getdoctype meta, data import, command palette search, system prefs, sidebar (P5).
package admin

import (
	"context"

	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	if err := seedLanguages(context.Background(), p); err != nil {
		return err
	}
	registerSettingsHooks(p)
	registerSidebar(p)
	registerMeta(p)
	registerSystem(p)
	registerCommandPalette(p)
	registerMetaMethods(p)
	registerDataImport(p, f)
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
