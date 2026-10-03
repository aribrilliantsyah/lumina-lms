// Package job ports the job board (lms/job: Job Opportunity, LMS Job
// Application) and the job methods of lms/lms/api.py.
package job

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Doctype names owned by this area.
const (
	DocJob         = "Job Opportunity"
	DocApplication = "LMS Job Application"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerControllers(p, f)
	registerAttachments(p, f)
	registerPermissions(p)
	registerMethods(p)
	registerJobs(p)
	return nil
}

// Mount registers non-method HTTP routes for this area (none).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
