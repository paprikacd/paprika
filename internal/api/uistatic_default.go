//go:build !release_ui

package apiserver

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed all:uistatic
var uiFiles embed.FS

func uiStaticFS() (fs.FS, error) {
	sub, err := fs.Sub(uiFiles, "uistatic")
	if err != nil {
		return nil, fmt.Errorf("open embedded UI files: %w", err)
	}
	return sub, nil
}
