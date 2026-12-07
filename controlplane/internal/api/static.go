// Package api hosts the HTTP surface of the control plane. This file owns
// static hosting of the built console: files under the console build
// directory are served at "/", and any non-API client route falls back to
// index.html so the browser router can take over.
package api

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// reservedPrefixes are server-owned paths. The static handler never answers
// them with index.html, so a missing API route is a real 404 instead of a
// silent console page. /healthz and /readyz are root probes (task 2).
var reservedPrefixes = []string{"/api/", "/internal/"}

var reservedExact = map[string]struct{}{
	"/api":     {},
	"/healthz": {},
	"/readyz":  {},
}

// StaticHandler serves a built single-page app from fsys.
type StaticHandler struct {
	fsys  fs.FS
	index []byte
}

// NewStaticHandler reads index.html once and returns a handler for the build
// directory. A missing index.html is an error: an empty console must fail at
// startup rather than serve 404s for every page.
func NewStaticHandler(fsys fs.FS) (*StaticHandler, error) {
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return nil, err
	}
	return &StaticHandler{fsys: fsys, index: index}, nil
}

func isReserved(p string) bool {
	if _, ok := reservedExact[p]; ok {
		return true
	}
	for _, prefix := range reservedPrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func (h *StaticHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	for _, segment := range strings.Split(r.URL.Path, "/") {
		if segment == ".." {
			http.NotFound(w, r)
			return
		}
	}
	urlPath := path.Clean("/" + r.URL.Path)
	if isReserved(urlPath) {
		http.NotFound(w, r)
		return
	}

	if urlPath != "/" {
		name := strings.TrimPrefix(urlPath, "/")
		if info, err := fs.Stat(h.fsys, name); err == nil && !info.IsDir() {
			if data, err := fs.ReadFile(h.fsys, name); err == nil {
				h.serveAsset(w, r, name, info.ModTime(), data)
				return
			}
		}
	}

	h.serveIndex(w, r)
}

func (h *StaticHandler) serveAsset(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, data []byte) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(name, "assets/") {
		// Vite fingerprints asset names, so they are immutable.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, name, modTime, bytes.NewReader(data))
}

func (h *StaticHandler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(h.index)
}
