// Package web embeds the built single-page panel.
package web

import "embed"

// Dist holds the Vite build output. Rebuild with `make web`.
//
//go:embed dist
var Dist embed.FS
