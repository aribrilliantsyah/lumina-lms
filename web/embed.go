// Package webdist embeds the vite build output.
package webdist

import "embed"

// Dist holds web/dist (built by `make frontend`).
//
//go:embed all:dist
var Dist embed.FS
