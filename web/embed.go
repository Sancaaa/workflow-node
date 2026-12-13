package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The Svelte 5 + Vite SPA built into web/static/dist, plus logos and avatar
// assets in web/static/ (without legacy app.js / style.css / index.html).
//
//go:embed all:static/dist static/*.svg static/sadaharu.jpg
var files embed.FS

// Static serves the compiled Svelte 5 SPA from static/dist with SPA fallback
// for extensionless routes, and root SVG/avatar files from static/.
func Static() (http.Handler, error) {
	distFS, err := fs.Sub(files, "static/dist")
	if err != nil {
		return nil, err
	}
	rootFS, err := fs.Sub(files, "static")
	if err != nil {
		return nil, err
	}
	distServer := http.FileServer(http.FS(distFS))
	rootServer := http.FileServer(http.FS(rootFS))

	hasFile := func(fsys fs.FS, name string) bool {
		info, err := fs.Stat(fsys, name)
		return err == nil && !info.IsDir()
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		clean := path.Clean("/" + r.URL.Path)
		rel := strings.TrimPrefix(clean, "/")
		if rel == "" {
			rel = "index.html"
		}

		if hasFile(distFS, rel) {
			if strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			distServer.ServeHTTP(w, r)
			return
		}

		if !strings.Contains(rel, "/") && (strings.HasSuffix(rel, ".svg") || rel == "sadaharu.jpg") && hasFile(rootFS, rel) {
			w.Header().Set("Cache-Control", "no-cache")
			rootServer.ServeHTTP(w, r)
			return
		}

		if path.Ext(rel) != "" {
			http.NotFound(w, r)
			return
		}

		// SPA fallback to index.html for client-side routes (e.g. /apps/1, /settings).
		r2 := r.Clone(r.Context())
		u := *r.URL
		u.Path = "/"
		r2.URL = &u
		w.Header().Set("Cache-Control", "no-cache")
		distServer.ServeHTTP(w, r2)
	}), nil
}
