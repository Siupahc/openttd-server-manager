// Package web embeds the built frontend assets into the Go binary.
package web

import (
	"embed"
	"fmt"
	"io/fs"
)

// The all: prefix includes dotfiles, so dist/.gitkeep keeps this directive
// valid even before the frontend has been built.
//
//go:embed all:dist
var distFS embed.FS

// DistFS returns the embedded contents of web/dist.
func DistFS() (fs.FS, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, fmt.Errorf("open embedded dist: %w", err)
	}
	return sub, nil
}
