// Package web holds the files of patcc's page.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var static embed.FS

// Files are the files of the page, index.html at the root.
func Files() fs.FS {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the name is a valid one
	}
	return files
}
