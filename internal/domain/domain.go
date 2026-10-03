// Package domain registers every LMS area with the platform.
//
// Each area lives in its own package under internal/domain/<area> and exposes
//
//	func Register(p *platform.Platform, f *files.Files) error
//
// which registers whitelisted methods (p.Methods), lifecycle hooks (p.Hooks),
// permission hooks (p.Perm) and periodic jobs (p.Periodic). Areas that serve
// non-method HTTP routes also expose Mount(p, e, f).
package domain

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Registrar is an area's Register function.
type Registrar func(p *platform.Platform, f *files.Files) error

// Mounter is an area's Mount function.
type Mounter func(p *platform.Platform, e *echo.Echo, f *files.Files)

var (
	registrars []Registrar
	mounters   []Mounter
)

// Add records an area's Register (called from areas.go).
func add(r Registrar) { registrars = append(registrars, r) }

// addMount records an area's Mount.
func addMount(m Mounter) { mounters = append(mounters, m) }

// RegisterAll runs every area's Register.
func RegisterAll(p *platform.Platform, f *files.Files) error {
	for _, r := range registrars {
		if err := r(p, f); err != nil {
			return err
		}
	}
	return nil
}

// Mount runs every area's Mount.
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) {
	for _, m := range mounters {
		m(p, e, f)
	}
}
