// Package web embeds the built frontend (the contents of web/dist,
// produced by `npm run build`) into the Go binary so the server can serve
// the UI without a separate static file host or CDN. The go:embed
// directive below requires web/dist to exist at `go build` time — the
// Dockerfile's frontend build stage populates it before the Go build
// stage runs; for local development without Docker, run
// `cd web && npm install && npm run build` first, or `make frontend`.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// DistFS returns the embedded frontend build output rooted at "dist", so
// callers can do DistFS().Open("index.html") instead of
// DistFS().Open("dist/index.html").
func DistFS() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}
