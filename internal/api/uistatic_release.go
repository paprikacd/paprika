//go:build release_ui

package apiserver

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed all:uistatic_build
var uiFiles embed.FS

func uiStaticFS() (fs.FS, error) {
	sub, err := fs.Sub(uiFiles, "uistatic_build")
	if err != nil {
		return nil, fmt.Errorf("open release embedded UI files: %w", err)
	}
	return sub, nil
}
