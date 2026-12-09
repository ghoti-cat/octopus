package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/ghoti-cat/octopus/web"
)

// spaHandler serves the embedded frontend bundle, falling back to index.html
// for client-side routes, or to web.FallbackHTML when no bundle is embedded.
func spaHandler() http.Handler {
	dist, err := web.DistFS()
	if err != nil || !web.HasBuiltUI() {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(web.FallbackHTML))
		})
	}
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if info, statErr := fs.Stat(dist, name); statErr == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFileFS(w, r, dist, "index.html")
	})
}
