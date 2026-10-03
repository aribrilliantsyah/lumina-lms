// Package helpdocs embeds the Help Center articles served at /docs.
// Each content/<slug>.md starts with a "# Title" line.
package helpdocs

import "embed"

// Content holds content/*.md.
//
//go:embed content
var Content embed.FS
