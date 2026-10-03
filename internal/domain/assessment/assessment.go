// Package assessment — Quizzes, questions, assignments, programming exercises and their submissions (P3).
package assessment

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

type module struct {
	p *platform.Platform
	f *files.Files
	r rules
}

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	m := &module{p: p, f: f, r: rules{p: p}}
	m.r.register()
	m.registerHooks()
	m.registerFileAccess()
	m.registerMethods()
	return nil
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {}
