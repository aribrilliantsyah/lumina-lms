// Package community — Signup, members, roles, profile, badges, streaks, discussions, announcements, statistics (P5).
package community

import (
	"github.com/labstack/echo/v5"

	"lms/internal/files"
	"lms/internal/platform"
)

// Register registers methods, hooks, permission rules and jobs for this area.
func Register(p *platform.Platform, f *files.Files) error {
	registerMembers(p)
	registerBadges(p)
	registerProfile(p)
	registerDiscussions(p)
	registerSignup(p)
	return registerStatistics(p)
}

// Mount registers non-method HTTP routes for this area (none by default).
func Mount(p *platform.Platform, e *echo.Echo, f *files.Files) { mountPages(p, e) }
