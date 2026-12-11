// Package web holds the static remote control UI. The same files are embedded
// into the Go binary and published to GitHub Pages as a standalone demo.
package web

import "embed"

// Assets contains the static UI files (index.html, app.css, app.js, icon.svg).
//
//go:embed index.html app.css app.js icon.svg
var Assets embed.FS
