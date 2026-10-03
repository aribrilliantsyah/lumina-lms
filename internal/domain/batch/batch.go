// Package batch — Batches, programs, live classes, timetable (P4).
package batch

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerPermissions(p)
	registerBatch(p)
	registerProgram(p)
	registerLiveClass(p)
	registerEnrollment(p)
	registerBatchReads(p)
	registerBatchMisc(p)
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
