// Package web embeds the panel templates and stylesheet.
package web

import "embed"

// FS holds templates and static assets.
//
//go:embed templates/*.html static/*
var FS embed.FS
