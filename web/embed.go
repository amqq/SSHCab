// Package web embeds the built admin panel (web/dist) into the binary.
//
// Build the panel with `make web` (or `npm run build` in this directory)
// before `go build`; otherwise the binary serves a "not built" page.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built panel files rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is always embedded
	}
	return sub
}
