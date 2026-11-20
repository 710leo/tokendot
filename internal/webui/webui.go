// Package webui embeds the built web interface.
//
// The build copies web/dist into ./dist before compiling. Without that step
// the directory holds only a placeholder and FS returns nil, which makes the
// server show a short notice instead.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built interface, or nil when it was not built in.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
