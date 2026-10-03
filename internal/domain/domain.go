// Package domain defines how LMS areas plug into the platform.
//
// Each area lives in internal/domain/<area> and exposes
//
//	func Register(p *platform.Platform, f *files.Files) error
//	func Mount(p *platform.Platform, e *echo.Echo, f *files.Files)
//
// Register adds whitelisted methods (p.Methods), lifecycle hooks (p.Hooks),
// permission hooks (p.Perm), file access rules (f.RegisterAccess) and periodic
// jobs (p.Periodic). Mount adds non-method HTTP routes. The full list lives in
// internal/domain/all.
package domain

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Area is one pluggable LMS area.
type Area struct {
	Name     string
	Register func(p *platform.Platform, f *files.Files) error
	Mount    func(p *platform.Platform, e *echo.Echo, f *files.Files)
}

// RegisterAll runs Register of every area.
func RegisterAll(p *platform.Platform, f *files.Files, areas []Area) error {
	for _, a := range areas {
		if a.Register != nil {
			if err := a.Register(p, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// MountAll runs Mount of every area.
func MountAll(p *platform.Platform, e *echo.Echo, f *files.Files, areas []Area) {
	for _, a := range areas {
		if a.Mount != nil {
			a.Mount(p, e, f)
		}
	}
}
