// Package server wires the REST API and the embedded frontend together
// into a single http.Handler.
package server

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Coolknight/Mangarium/internal/api"
	"github.com/Coolknight/Mangarium/internal/auth"
	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/task"
	"github.com/Coolknight/Mangarium/web"
)

// New builds the top-level HTTP handler: the REST API under /api/, and the
// embedded frontend for everything else with an SPA fallback to
// index.html so a hard refresh on a client-side route still works. version
// is surfaced via the API (see internal/api) so it's easy to confirm which
// build is actually running. The embedded frontend itself is never
// auth-gated (it's just the static app shell); the SPA shows a login
// screen on its own once its first API call comes back 401.
func New(tasks *task.Manager, reg *providers.Registry, authSvc *auth.Auth, libraryRoot, version string) (http.Handler, error) {
	mux := http.NewServeMux()

	api.New(tasks, reg, authSvc, libraryRoot, version).Register(mux)

	dist, err := web.DistFS()
	if err != nil {
		return nil, err
	}
	mux.Handle("/", spaHandler(dist))

	return withLogging(mux), nil
}

// spaHandler serves static files from dist, falling back to index.html for
// any path that isn't a real file so client-side routing survives reloads.
//
// The fallback can't just rewrite the request path to "/index.html" and
// hand it back to http.FileServer: FileServer special-cases any path
// ending in "index.html" and 301-redirects it to "./" (a heuristic meant
// to keep the literal filename out of the address bar for normal
// directory-index requests), which would send every unmatched route into
// a redirect loop. Serving index.html via http.ServeContent directly
// sidesteps that check entirely.
func spaHandler(dist fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(dist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			fileServer.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(dist, p); err != nil {
			serveIndex(w, r, dist)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	f, err := dist.Open("index.html")
	if err != nil {
		http.Error(w, "index.html not found in embedded frontend build", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "embedded index.html is not seekable", http.StatusInternalServerError)
		return
	}
	stat, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, "index.html", stat.ModTime(), rs)
}

func withLogging(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		slog.Debug("http request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}
