package api

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
)

const tokenCookie = "tokendot_token"

// auth requires the access token on every request, static files included. A
// browser gets it once through ?token=..., which sets a cookie and redirects
// to the same URL without the token, so the token does not linger in history.
//
// The command line has a token of its own, which opens only the requests that
// forCLI accepts and is never turned into a cookie.
func (s *server) auth(next http.Handler, forCLI func(*http.Request) bool) http.Handler {
	want := []byte(s.Token)
	ok := func(got string) bool {
		return subtle.ConstantTimeCompare([]byte(got), want) == 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if q := r.URL.Query(); q.Has("token") && ok(q.Get("token")) {
				http.SetCookie(w, &http.Cookie{
					Name:     tokenCookie,
					Value:    s.Token,
					Path:     "/",
					HttpOnly: true,
					// Lax, not Strict: the link is often opened from another app or
					// page, and a Strict cookie is left off the redirect that follows,
					// which would answer 401. Lax still keeps the cookie off cross-site
					// requests other than top-level GET navigations, and writes are
					// checked against Origin separately.
					SameSite: http.SameSiteLaxMode,
				})
				q.Del("token")
				target := "/" + strings.TrimLeft(r.URL.EscapedPath(), "/")
				// Collapsing leading slashes keeps "//host" from becoming a
				// scheme-relative redirect to another site.
				if len(q) > 0 {
					target += "?" + q.Encode()
				}
				http.Redirect(w, r, target, http.StatusFound)
				return
			}
		}
		if h, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
			if ok(h) {
				next.ServeHTTP(w, r)
				return
			}
			if s.CLIToken != "" && subtle.ConstantTimeCompare([]byte(h), []byte(s.CLIToken)) == 1 {
				if !forCLI(r) {
					writeError(w, http.StatusForbidden, codeUserOnly, "only the user can do this, in the TokenDot window")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
		}
		if c, err := r.Cookie(tokenCookie); err == nil && ok(c.Value) {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, codeUnauthorized, "missing or wrong access token")
	})
}

// localOnly rejects requests that a web page on another origin could make.
// The Host check stops DNS rebinding: a page on evil.example whose name now
// resolves to 127.0.0.1 still sends Host: evil.example. The Origin check stops
// cross-site writes; reads are already protected by the token and by never
// sending CORS headers.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHostPort(r.Host) {
			writeError(w, http.StatusForbidden, codeForbidden, "requests must be addressed to 127.0.0.1 or localhost")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if o := r.Header.Get("Origin"); o != "" && !isLocalOrigin(o) {
				writeError(w, http.StatusForbidden, codeForbidden, "cross-origin request refused")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return isLocalHostPort(u.Host)
}

// isLocalHostPort reports whether hostport is 127.0.0.1:<port> or
// localhost:<port>.
func isLocalHostPort(hostport string) bool {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
		return false
	}
	if port == "" || len(port) > 5 {
		return false
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// recoverPanics turns a panic in a handler into a logged 500 instead of a
// dropped connection.
func (s *server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &trackingWriter{ResponseWriter: w}
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p) // the server's own signal to abort the response silently
			}
			s.Logger.Error("panic serving request", "method", r.Method, "path", r.URL.Path,
				"panic", p, "stack", string(debug.Stack()))
			if !tw.wrote {
				writeError(w, http.StatusInternalServerError, codeInternal, "internal error")
			}
		}()
		next.ServeHTTP(tw, r)
	})
}

// trackingWriter records whether the response has started, so a recovered
// panic does not append an error body to a half-written response.
type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackingWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer's Flush
// and deadline methods, which the event stream needs.
func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }
