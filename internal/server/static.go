// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// baseTag is the placeholder in index.html that the server rewrites to the
// configured base path, so the frontend works under a sub path like /db.
const baseTag = `<base href="/" />`

// staticHandler serves the single page application. Unknown paths that do not
// look like files get index.html, so client side routes survive a reload.
func staticHandler(files fs.FS, basePath string) http.Handler {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		index = []byte("<!doctype html><title>Tuplekit</title><p>The frontend was not built. Run npm run build in web/.</p>")
	}
	index = bytes.Replace(index, []byte(baseTag), []byte(`<base href="`+html.EscapeString(basePath)+`/" />`), 1)
	fileServer := http.FileServerFS(files)

	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(index)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p == "" || p == "index.html" {
			serveIndex(w)
			return
		}
		if st, err := fs.Stat(files, p); err == nil && !st.IsDir() {
			if strings.HasPrefix(p, "assets/") {
				// Vite puts a content hash into every asset name.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + p
			fileServer.ServeHTTP(w, r2)
			return
		}
		if path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
		serveIndex(w)
	})
}
