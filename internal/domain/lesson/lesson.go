// Package lesson — Chapters and lessons: outline, lesson body, ordering, progress, SCORM, serve_resource, video watch (P2).
package lesson

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
