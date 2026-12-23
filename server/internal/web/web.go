// Package web holds the one page, built into the binary. There is no build
// step and nothing is loaded from anywhere else.
package web

import (
	"embed"
	"net/http"
	"path"
	"strings"
)

//go:embed static
var files embed.FS

var types = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

// Handler serves the page at / and its files under /static/. Security headers
// come from the caller.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/static/")
		if r.URL.Path == "/" {
			name, ok = "index.html", true
		}
		if !ok || strings.Contains(name, "/") || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		data, err := files.ReadFile("static/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ext := path.Ext(name)
		w.Header().Set("Content-Type", types[ext])
		if ext == ".woff2" {
			w.Header().Set("Cache-Control", "private, max-age=604800")
		}
		w.Write(data)
	})
}
