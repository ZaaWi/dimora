// Package web embeds the compiled single-page application (web/dist).
package web

import (
	"embed"
	"io/fs"
)

// The dist directory always holds a .gitkeep so the package compiles before
// the first `npm run build`; the server answers 503 until index.html exists.
//
//go:embed all:dist
var dist embed.FS

// Dist returns the built SPA rooted at its index.html.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
