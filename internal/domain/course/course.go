// Package course — Courses: catalogue, details, categories, reviews, enrollment, course progress, import/export (P2).
package course

import (
	"context"

	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	ensureEnrollmentUniqueConstraint(p)
	if p.Pool != nil && tableExists(context.Background(), p.Pool, "lms_enrollment") {
		if _, err := shareMissingEnrollments(context.Background(), p); err != nil {
			return err
		}
	}
	registerPerms(p)
	registerControllers(p, f)
	registerReads(p)
	registerWrites(p)
	registerImportExport(p, f)
	registerJobs(p)
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
