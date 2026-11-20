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
	http.ServeContent(w, r, name, st.ModTime(), rs)
	return true
}
