package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func dist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"index.html":              "<!doctype html><title>Haruspex</title>",
		"favicon.ico":             "icon",
		"assets/index-abc123.js":  "console.log(1)",
		"assets/index-abc123.css": "body{}",
	}
	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Something outside the directory that must stay unreachable.
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func get(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestServing(t *testing.T) {
	h := New(dist(t))
	if !h.Available() {
		t.Fatal("Available should be true")
	}
	const html, immutable, revalidate = "text/html", "public, max-age=31536000, immutable", "no-cache"
	cases := []struct {
		target      string
		status      int
		contentType string // prefix
		cache       string
		body        string // substring
	}{
		{"/", 200, html, revalidate, "<title>Haruspex"},
		{"/index.html", 200, html, revalidate, "<title>Haruspex"},
		{"/competitions/3/props/open", 200, html, revalidate, "<title>Haruspex"},
		{"/login?redirect=%2Faccount", 200, html, revalidate, "<title>Haruspex"},
		{"/apiary", 200, html, revalidate, "<title>Haruspex"}, // not under /api/
		{"/mcpx", 200, html, revalidate, "<title>Haruspex"},   // not /mcp
		{"/assets", 200, html, revalidate, "<title>Haruspex"}, // a directory is not served or listed
		{"/assets/index-abc123.js", 200, "text/javascript", immutable, "console.log"},
		{"/assets/index-abc123.css", 200, "text/css", immutable, "body{}"},
		{"/favicon.ico", 200, "image/", revalidate, "icon"},
		{"/assets/index-old999.js", 404, "text/plain", "", "404"}, // stale chunk: a 404, not HTML
		{"/../secret.txt", 200, html, revalidate, "<title>Haruspex"},
		{"/assets/../../secret.txt", 200, html, revalidate, "<title>Haruspex"},
		{"/api/v1/nope", 404, "application/json", "", `"code":"NOT_FOUND"`},
		{"/api", 404, "application/json", "", `"code":"NOT_FOUND"`},
		{"/mcp", 404, "application/json", "", `"code":"NOT_FOUND"`},
		{"/mcp/x", 404, "application/json", "", `"code":"NOT_FOUND"`},
		{"/oauth/nope", 404, "application/json", "", `"code":"NOT_FOUND"`},
		{"/.well-known/nope", 404, "application/json", "", `"code":"NOT_FOUND"`},
	}
	for _, c := range cases {
		t.Run(c.target, func(t *testing.T) {
			rec := get(h, "GET", c.target)
			if rec.Code != c.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, c.status, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, c.contentType) {
				t.Errorf("Content-Type = %q, want prefix %q", ct, c.contentType)
			}
			if c.cache != "" && rec.Header().Get("Cache-Control") != c.cache {
				t.Errorf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), c.cache)
			}
			if !strings.Contains(rec.Body.String(), c.body) {
				t.Errorf("body %q lacks %q", rec.Body.String(), c.body)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Error("served a file from outside the directory")
			}
		})
	}
}

func TestMethods(t *testing.T) {
	h := New(dist(t))
	if rec := get(h, "HEAD", "/competitions"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD: %d with %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := get(h, "POST", "/competitions"); rec.Code != 405 {
		t.Errorf("POST to a page: %d, want 405", rec.Code)
	}
	// An unknown API path is a JSON 404 whatever the method.
	if rec := get(h, "POST", "/api/v1/nope"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("POST to unknown API path: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMissingDist(t *testing.T) {
	h := New(filepath.Join(t.TempDir(), "does-not-exist"))
	if h.Available() {
		t.Fatal("Available should be false")
	}
	if rec := get(h, "GET", "/"); rec.Code != 404 || strings.Contains(rec.Header().Get("Content-Type"), "html") {
		t.Errorf("page without a build: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := get(h, "GET", "/api/v1/nope"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("API 404 must still work: %d %s", rec.Code, rec.Body.String())
	}
}

func TestWithPolicySendsTheContentSecurityPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := New(dir).WithPolicy(
		[]string{"https://img.example"},
		[]string{"https://errors.example"},
		[]string{"https://idp.example"},
	)
	want := "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob: https://img.example; font-src 'self' data:; " +
		"connect-src 'self' https://errors.example; worker-src 'self' blob:; frame-src 'none'; object-src 'none'; " +
		"base-uri 'self'; form-action 'self' https://idp.example; frame-ancestors 'none'"
	for _, target := range []string{"/", "/competitions/3", "/index.html"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("%s: policy = %q, want %q", target, got, want)
		}
	}

	// With nothing configured the page may reach this site only.
	rec := httptest.NewRecorder()
	New(dir).WithPolicy(nil, nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	got := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(got, "connect-src 'self';") || !strings.Contains(got, "img-src 'self' data: blob:;") {
		t.Errorf("unconfigured policy = %q", got)
	}
}

// Every response says nosniff (cmd/haruspex), so a browser refuses a script,
// stylesheet or font whose Content-Type is wrong. These are the kinds of
// file the build produces. The runtime image has no mime table of its own,
// so the types come from Go's built-in one, except the font's, which is
// recognised by its first bytes.
func TestBuiltFilesHaveTheirOwnContentType(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, content, want string }{
		{"index.html", "<!doctype html>", "text/html"},
		{"theme.js", "x", "text/javascript"},
		{"assets/a-1.js", "x", "text/javascript"},
		{"assets/a-1.css", "x", "text/css"},
		{"assets/a-1.woff2", "wOF2\x00\x01\x00\x00", "font/woff2"},
		{"favicon.ico", "\x00\x00\x01\x00", "image/"},
	} {
		if err := os.WriteFile(filepath.Join(dir, c.name), []byte(c.content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := get(New(dir), "GET", "/"+c.name).Header().Get("Content-Type"); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: Content-Type = %q, want %q", c.name, got, c.want)
		}
	}
}
