package web

import (
	"embed"
	"io/fs"
)

// assets embeds the production frontend build (web/dist). It is rebuilt by `npm run build`.
//
//go:embed all:dist
var assets embed.FS

// FS returns the embedded frontend rooted at the dist directory (index.html at root).
func FS() (fs.FS, error) {
	return fs.Sub(assets, "dist")
}