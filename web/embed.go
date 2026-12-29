// Package web holds the built frontend, embedded into the binaries.
package web

import "embed"

// Dist is the content of web/dist. It holds only .gitkeep until a frontend is built.
//
//go:embed all:dist
var Dist embed.FS
