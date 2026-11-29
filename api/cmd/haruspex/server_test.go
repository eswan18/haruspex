package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/schema"
	"github.com/eswan18/haruspex/api/internal/testdb"
	"github.com/eswan18/haruspex/api/internal/web"
)

// testJWTSecret signs the unsubscribe tokens of the server under test.
const testJWTSecret = "test-secret"

// startServer runs the real handler and serve loop on a free port, against a
// testdb database, after the same schema check main runs.
func startServer(t *testing.T) (baseURL string, shutdown func() error) {
	t.Helper()
	d := testdb.New(t)
	if err := schema.Check(context.Background(), d.App); err != nil {
		t.Fatalf("schema check: %v", err)
	}

	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html><title>Haruspex</title>"), 0o644); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	baseURL = "http://" + listener.Addr().String()
	handler := newHandler(Deps{Config: config.Config{AppBaseURL: baseURL, JWTSecret: testJWTSecret}, Pool: d.App}, web.New(dist))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, handler) }()
	stopped := false
	shutdown = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("server did not shut down")
			return nil
		}
	}
	t.Cleanup(func() { _ = shutdown() })
	return baseURL, shutdown
}

func do(t *testing.T, method, url string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestServer(t *testing.T) {
	base, shutdown := startServer(t)

	t.Run("health", func(t *testing.T) {
		resp, body := do(t, "GET", base+"/api/health", nil)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		var got map[string]string
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("body %q: %v", body, err)
		}
		if len(got) != 2 || got["status"] != "ok" || !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`).MatchString(got["timestamp"]) {
			t.Errorf("body = %s", body)
		}
		if !strings.HasPrefix(body, `{"status":"ok","timestamp":"`) {
			t.Errorf("field order changed: %s", body)
		}
		for header, want := range map[string]string{
			"Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "GET, OPTIONS", "Access-Control-Allow-Headers": "*",
		} {
			if resp.Header.Get(header) != want {
				t.Errorf("%s = %q, want %q", header, resp.Header.Get(header), want)
			}
		}
		if resp.Header.Get("X-Request-Id") == "" {
			t.Error("no request id on the response")
		}
	})

	t.Run("health preflight", func(t *testing.T) {
		resp, body := do(t, "OPTIONS", base+"/api/health", nil)
		if resp.StatusCode != 200 || body != "" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("OPTIONS: %d %q %q", resp.StatusCode, body, resp.Header.Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("SPA fallback", func(t *testing.T) {
		for _, path := range []string{"/", "/competitions/3/standings", "/login"} {
			resp, body := do(t, "GET", base+path, nil)
			if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
				!strings.Contains(body, "<title>Haruspex") || resp.Header.Get("Cache-Control") != "no-cache" {
				t.Errorf("%s: %d %q %q", path, resp.StatusCode, resp.Header.Get("Content-Type"), body)
			}
		}
	})

	t.Run("unknown API paths are JSON 404s, never the page", func(t *testing.T) {
		// /mcp itself is served now (internal/mcp); /mcp/x is still unknown.
		for _, path := range []string{"/api/v1/nope", "/api/nope", "/mcp/x", "/oauth/nope", "/.well-known/nope"} {
			resp, body := do(t, "GET", base+path, nil)
			if resp.StatusCode != 404 || resp.Header.Get("Content-Type") != "application/json" ||
				strings.TrimSpace(body) != `{"error":{"code":"NOT_FOUND","message":"Not found"}}` {
				t.Errorf("%s: %d %q %s", path, resp.StatusCode, resp.Header.Get("Content-Type"), body)
			}
		}
	})

	t.Run("cross-site check guards /api/v1 and nothing else", func(t *testing.T) {
		resp, body := do(t, "POST", base+"/api/v1/anything", map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"})
		if resp.StatusCode != 403 || !strings.Contains(body, "UNAUTHORIZED") {
			t.Errorf("cross-site POST: %d %s", resp.StatusCode, body)
		}
		// Same-origin passes the check and reaches the (absent) route.
		resp, body = do(t, "POST", base+"/api/v1/anything", map[string]string{"Content-Type": "application/json", "Origin": base})
		if resp.StatusCode != 404 || !strings.Contains(body, "NOT_FOUND") {
			t.Errorf("same-origin POST: %d %s", resp.StatusCode, body)
		}
		// Outside /api/v1 the check does not apply: a mail client's one-click
		// POST reaches the unsubscribe handler, which answers for its token.
		resp, body = do(t, "POST", base+"/api/unsubscribe", map[string]string{"Origin": "https://mail.example"})
		if resp.StatusCode != 400 || strings.TrimSpace(body) != "This unsubscribe link is not valid." {
			t.Errorf("POST outside /api/v1: %d %q, want the unsubscribe handler's own 400", resp.StatusCode, body)
		}
	})

	t.Run("the API routes are registered and answer an anonymous caller", func(t *testing.T) {
		resp, body := do(t, "GET", base+"/api/v1/competitions", nil)
		if resp.StatusCode != 200 || !strings.HasPrefix(strings.TrimSpace(body), "[") || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("GET /competitions: %d %q %s", resp.StatusCode, resp.Header.Get("Cache-Control"), body)
		}
		resp, body = do(t, "GET", base+"/api/v1/categories", nil)
		if resp.StatusCode != 401 || strings.TrimSpace(body) != `{"error":{"code":"UNAUTHORIZED","message":"You must be logged in to view categories"}}` {
			t.Errorf("GET /categories: %d %s", resp.StatusCode, body)
		}
		resp, body = do(t, "GET", base+"/api/v1/competitions/abc", nil)
		if resp.StatusCode != 400 || strings.TrimSpace(body) != `{"error":{"code":"VALIDATION_ERROR","message":"Invalid request parameters"}}` {
			t.Errorf("GET /competitions/abc: %d %s", resp.StatusCode, body)
		}
	})

	// E56 sits under /api/v1 but must work with no session at all: it is
	// what the /unsubscribe page calls for a reader who clicked a link in
	// their mail.
	t.Run("E56 unsubscribe-preview works with no session", func(t *testing.T) {
		token, err := notify.NewSigner(testJWTSecret).Sign(42, notify.MemberAdded)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := do(t, "GET", base+"/api/v1/unsubscribe-preview?t="+url.QueryEscape(token), nil)
		if resp.StatusCode != 200 || strings.TrimSpace(body) != `{"type":"competition.member_added"}` {
			t.Errorf("valid token: %d %s", resp.StatusCode, body)
		}
		resp, body = do(t, "GET", base+"/api/v1/unsubscribe-preview?t=nonsense", nil)
		if resp.StatusCode != 400 || strings.TrimSpace(body) != `{"error":{"code":"VALIDATION_ERROR","message":"This unsubscribe link is not valid."}}` {
			t.Errorf("bad token: %d %s", resp.StatusCode, body)
		}
	})

	t.Run("graceful shutdown", func(t *testing.T) {
		if err := shutdown(); err != nil {
			t.Fatalf("serve returned %v", err)
		}
		if _, err := http.Get(base + "/api/health"); err == nil {
			t.Error("the server still answers after shutdown")
		}
	})
}

// Health must answer without a database: a nil pool would crash any handler
// that touched it.
func TestHealthTouchesNoDatabase(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, listener, newHandler(Deps{}, web.New(filepath.Join(t.TempDir(), "missing"))))
	}()
	resp, body := do(t, "GET", "http://"+listener.Addr().String()+"/api/health", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("health without a database: %d %s", resp.StatusCode, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve returned %v", err)
	}
}

// Unknown paths and wrong methods under the server's prefixes are the JSON
// envelope, a route's own 404 and 405 are left alone, and the frontend keeps
// everything else. This goes through the real wiring with two routes of its
// own, and needs no database.
func TestRouterAnswers(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "gone" {
			http.Error(w, "handler's own 404", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte("thing " + r.PathValue("id")))
	})
	mux.HandleFunc("POST /api/v1/things", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		http.Error(w, "handler's own 405", http.StatusMethodNotAllowed)
	})
	mux.HandleFunc("POST /api/unsubscribe", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("GET /oauth/login", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })

	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<title>Haruspex</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Deps{Config: config.Config{AppBaseURL: "http://app.test"}}
	d.Auth = auth.NewFromPool(d.Config, nil)
	srv := httptest.NewServer(assemble(mux, d, web.New(dist)))
	defer srv.Close()

	const (
		notFound = `{"error":{"code":"NOT_FOUND","message":"Not found"}}`
		notAllow = `{"error":{"code":"VALIDATION_ERROR","message":"Method not allowed"}}`
	)
	jsonPOST := map[string]string{"Content-Type": "application/json", "Origin": "http://app.test"}
	cases := []struct {
		name, method, path string
		headers            map[string]string
		status             int
		body, allow        string // body "" = not checked; allow "" = no Allow header expected
	}{
		{"matched route", "GET", "/api/v1/things/7", nil, 200, "thing 7", ""},
		{"handler's own 404 passes through", "GET", "/api/v1/things/gone", nil, 404, "handler's own 404\n", ""},
		{"handler's own 405 passes through", "POST", "/api/v1/things", jsonPOST, 405, "handler's own 405\n", "POST"},
		{"wrong method, /api/v1", "DELETE", "/api/v1/things/7", map[string]string{"Content-Type": "application/json", "Origin": "http://app.test"}, 405, notAllow, "GET, HEAD"},
		{"wrong method on a GET route, unsafe verb", "POST", "/api/v1/things/7", jsonPOST, 405, notAllow, "GET, HEAD"},
		{"wrong method, outside /api/v1", "GET", "/api/unsubscribe", nil, 405, notAllow, "POST"},
		{"wrong method, /oauth", "POST", "/oauth/login", nil, 405, notAllow, "GET, HEAD"},
		{"unknown, /api/v1", "GET", "/api/v1/nope", nil, 404, notFound, ""},
		{"unknown, /api", "GET", "/api/nope", nil, 404, notFound, ""},
		{"unknown, /oauth", "POST", "/oauth/nope", nil, 404, notFound, ""},
		{"unknown, /.well-known", "GET", "/.well-known/nope", nil, 404, notFound, ""},
		{"/mcp", "GET", "/mcp", nil, 404, notFound, ""},
		{"cross-site refusal comes before the 405", "DELETE", "/api/v1/things/7", map[string]string{"Origin": "http://evil.test"}, 403,
			`{"error":{"code":"UNAUTHORIZED","message":"Cross-site request refused"}}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp, body := do(t, c.method, srv.URL+c.path, c.headers)
			if resp.StatusCode != c.status {
				t.Fatalf("status %d, want %d (%s)", resp.StatusCode, c.status, body)
			}
			if c.body != "" && strings.TrimSpace(body) != strings.TrimSpace(c.body) {
				t.Errorf("body %q, want %q", body, c.body)
			}
			if got := resp.Header.Get("Allow"); got != c.allow {
				t.Errorf("Allow = %q, want %q", got, c.allow)
			}
			if strings.HasPrefix(body, `{"error"`) {
				if resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" {
					t.Errorf("envelope headers: %q %q", resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"))
				}
			}
		})
	}

	t.Run("frontend keeps non-API paths", func(t *testing.T) {
		resp, body := do(t, "GET", srv.URL+"/competitions/3", nil)
		if resp.StatusCode != 200 || !strings.Contains(body, "<title>Haruspex") {
			t.Errorf("%d %s", resp.StatusCode, body)
		}
	})
}

// Every response from the origin carries a content security policy: pages
// the frontend's own, everything else one that lets a browser load nothing.
func TestEveryResponseCarriesAContentSecurityPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, listener, newHandler(Deps{}, web.New(dir).WithPolicy(nil, nil, nil)))
	}()
	base := "http://" + listener.Addr().String()
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/health", nonPagePolicy},
		{"GET", "/api/v1/no-such-thing", nonPagePolicy},
		{"DELETE", "/api/health", nonPagePolicy},
		{"GET", "/mcp/nope", nonPagePolicy},
		{"GET", "/", "script-src 'self'"},
		{"GET", "/competitions/3", "script-src 'self'"},
	} {
		resp, _ := do(t, c.method, base+c.path, nil)
		if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, c.want) {
			t.Errorf("%s %s: policy = %q, want it to contain %q", c.method, c.path, got, c.want)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve returned %v", err)
	}
}
