// Package web holds the built UI, embedded into the binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var build embed.FS

// Dist is the Vite build output; it has no index.html until `npm run build` has run.
func Dist() fs.FS {
	dist, err := fs.Sub(build, "build/dist")
	if err != nil {
		panic(err)
	}
	return dist
}
