package api

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const placeholderPage = `<!doctype html>
<meta charset="utf-8">
<title>TokenDot</title>
<p>TokenDot core is running. The web interface is not built into this binary.</p>
`

// static serves the built web interface. It does not use http.FileServer,
// which would redirect /index.html to / and list directories.
func (s *server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, codeMethodNotAllowed, "method not allowed")
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if s.Static == nil {
		if path.Ext(name) != "" && name != "index.html" {
			writeError(w, http.StatusNotFound, codeNotFound, "file not found")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		io.WriteString(w, placeholderPage)
		return
	}
	if s.serveFile(w, r, name) {
		return
	}
	// The frontend routes with the URL hash, so a path without an extension
	// only reaches here when typed by hand; give it the app instead of a 404.
	if path.Ext(name) == "" && s.serveFile(w, r, "index.html") {
		return
	}
	writeError(w, http.StatusNotFound, codeNotFound, "file not found")
}

// serveFile serves one regular file from Static and reports whether it
// exists.
func (s *server) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	f, err := s.Static.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return false
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		b, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		rs = bytes.NewReader(b)
	}
	switch {
	case strings.HasPrefix(name, "assets/"):
		// Vite puts a content hash in every asset name.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case name == "index.html":
		w.Header().Set("Cache-Control", "no-cache")
	}
	// A Content-Type already set keeps ServeContent from choosing one.
	w.Header().Set("Content-Type", staticType(name))
	http.ServeContent(w, r, name, st.ModTime(), rs)
	return true
}

// staticTypes are the Content-Types of the files the built interface holds.
// They are fixed here because http.ServeContent would take them from the
// operating system's table: on Windows that is the registry, which other
// programs edit, and a webview refuses a module script or a style sheet
// served as, say, text/plain, which leaves the window blank.
var staticTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
}

// staticType is name's Content-Type. Anything not in staticTypes is served as
// plain bytes rather than as whatever this machine thinks it is.
func staticType(name string) string {
	if t, ok := staticTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}
