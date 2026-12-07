// Package web embeds the single-page admin UI.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

// FS returns the UI files rooted at dist/.
func FS() fs.FS {
	f, _ := fs.Sub(dist, "dist")
	return f
}
