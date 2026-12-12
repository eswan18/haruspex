// Package web serves the built frontend (Vite's output directory) from the
// same origin as the API.
//
// It is not mounted in the mux. The server's router (cmd/haruspex/server.go)
// hands it any request that no registered route matches, so three kinds of
// request reach it:
//
//   - a file that exists in the directory is served as a static file;
//   - an unknown path under an API prefix gets a JSON 404, never the HTML
//     page, so an API client with a wrong URL is told so in its own format
//     (the router answers those itself; this is the same answer, should one
//     reach here);
//   - anything else is a client-side route and gets index.html.
//
// It serves only GET and HEAD, and a missing file under assets/ is a plain
// 404 rather than the page.
package web

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/eswan18/haruspex/api/internal/httpx"
)

// Cache policies. Vite names everything under assets/ after a hash of its
// content, so those can be cached for good. index.html names those files and
// must be revalidated on every load, or a deploy would not reach open tabs.
const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
)

// hashedPrefix is where Vite puts content-hashed files.
const hashedPrefix = "assets/"

// Handler serves the frontend. Build one with New.
type Handler struct {
	dir    string
	policy string
}

// WithPolicy makes every frontend response carry a Content-Security-Policy
// that lets a page load scripts only from this site, and reach nothing else
// except the image and request origins given (each already validated by
// config: a bare origin, so it cannot add a directive of its own).
//
// This is the wall behind the software factory's frontend rules
// (.github/guard/sensitive.ts): frontend changes can merge with nobody
// having read them, and whatever such a change does, the browser will not
// let it load code from, or make a request to, anywhere but here. It does
// not stop a page sending the reader somewhere else by navigating: that is
// what the text check and the owner's reading are for.
// Styles may be inline because every sheet injects its own. formAction is
// where a form may end up besides here: identity, which signing in and out
// redirect to, and browsers apply this directive to those redirects.
func (h *Handler) WithPolicy(imgSrc, connectSrc, formAction []string) *Handler {
	list := func(origins []string) string {
		if len(origins) == 0 {
			return ""
		}
		return " " + strings.Join(origins, " ")
	}
	h.policy = strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:" + list(imgSrc),
		"font-src 'self' data:",
		"connect-src 'self'" + list(connectSrc),
		"worker-src 'self' blob:",
		"frame-src 'none'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'" + list(formAction),
		"frame-ancestors 'none'",
	}, "; ")
	return h
}

// New returns a handler serving dist. The directory is looked at per
// request, not here, so it may be missing: the server then still runs and
// answers only the API (see Available).
func New(dist string) *Handler { return &Handler{dir: dist} }

// Available reports whether the frontend is there to serve, that is whether
// index.html exists. main logs a warning when it is not.
func (h *Handler) Available() bool {
	info, err := os.Stat(path.Join(h.dir, "index.html"))
	return err == nil && info.Mode().IsRegular()
}

// IsAPIPath reports whether p belongs to the server and not to the
// frontend's router: /api/, /mcp, /oauth/ and /.well-known/.
func IsAPIPath(p string) bool {
	return strings.HasPrefix(p, "/api/") || p == "/api" ||
		p == "/mcp" || strings.HasPrefix(p, "/mcp/") ||
		strings.HasPrefix(p, "/oauth/") || p == "/oauth" ||
		strings.HasPrefix(p, "/.well-known/") || p == "/.well-known"
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if IsAPIPath(r.URL.Path) {
		httpx.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.policy != "" {
		w.Header().Set("Content-Security-Policy", h.policy)
	}

	// path.Clean on a rooted path cannot climb above the root, and
	// fs.ValidPath then rejects anything odd that is left.
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && name != "index.html" && fs.ValidPath(name) {
		if h.serveFile(w, r, name) {
			return
		}
		// A missing hashed asset is a real 404. Answering with HTML would
		// hand a stale tab a page where it asked for a script.
		if strings.HasPrefix(name, hashedPrefix) {
			http.NotFound(w, r)
			return
		}
	}

	w.Header().Set("Cache-Control", cacheRevalidate)
	if !h.serveFile(w, r, "index.html") {
		http.Error(w, "The frontend is not built: no index.html in WEB_DIST.", http.StatusNotFound)
	}
}

// serveFile serves a regular file from the directory and reports whether it
// did. Directories are never served or listed.
func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := os.DirFS(h.dir).Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	seeker, ok := f.(interface {
		fs.File
		Seek(offset int64, whence int) (int64, error)
	})
	if !ok {
		return false
	}
	if w.Header().Get("Cache-Control") == "" {
		if strings.HasPrefix(name, hashedPrefix) {
			w.Header().Set("Cache-Control", cacheImmutable)
		} else {
			w.Header().Set("Cache-Control", cacheRevalidate)
		}
	}
	// ServeContent sets Content-Type from the extension and handles
	// Last-Modified, ranges and HEAD.
	http.ServeContent(w, r, info.Name(), info.ModTime(), seeker)
	return true
}
