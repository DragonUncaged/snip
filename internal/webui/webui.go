// Package webui embeds the built frontend (Next.js static export). The build
// pipeline copies web/out into dist/ before compiling the server, so the
// final binary is fully self-contained.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the frontend files rooted at the export directory.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
