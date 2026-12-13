package server

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// The web console is built from server/web and embedded at compile time.
// dist is produced by `make console` (Vite); a minimal fallback page keeps
// source builds working without Node.js.
//
//go:embed all:web/dist
var consoleFS embed.FS

// consoleHandler serves the embedded single-page console.
func (s *Server) consoleHandler() http.Handler {
	sub, err := fs.Sub(consoleFS, "web/dist")
	if err != nil {
		panic("server: embedded console missing: " + err.Error())
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if _, err := fs.Stat(sub, path); err != nil {
			// SPA fallback: unknown paths render the app shell.
			r.URL.Path = "/"
		} else if strings.HasPrefix(path, "assets/") {
			// Hashed asset filenames are immutable.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-cache")
			// Basic hardening headers for the admin surface.
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Security-Policy",
				"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		}
		fileServer.ServeHTTP(w, r)
	})
}
