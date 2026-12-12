package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/web"
)

// Through the real wiring: requests to /api/v1 and /mcp run with
// requestTimeout as their deadline, and nothing else does (sign-in, the
// one-click unsubscribe, health and the frontend's files). Needs no database.
func TestTheAPIAndMCPHaveARequestDeadline(t *testing.T) {
	report := func(w http.ResponseWriter, r *http.Request) {
		deadline, ok := r.Context().Deadline()
		if !ok {
			_, _ = w.Write([]byte("none"))
			return
		}
		left := time.Until(deadline)
		if left > requestTimeout || left < requestTimeout-5*time.Second {
			_, _ = w.Write([]byte("wrong: " + left.String()))
			return
		}
		_, _ = w.Write([]byte("deadline"))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/things", report)
	mux.HandleFunc("POST /api/v1/things", report)
	mux.HandleFunc("POST /mcp", report)
	mux.HandleFunc("GET /oauth/callback", report)
	mux.HandleFunc("POST /api/unsubscribe", report)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", report)

	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<title>Haruspex</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Deps{Config: config.Config{AppBaseURL: "http://app.test"}}
	d.Auth = auth.NewFromPool(d.Config, nil)
	srv := httptest.NewServer(assemble(mux, d, web.New(dist)))
	defer srv.Close()

	jsonPOST := map[string]string{"Content-Type": "application/json", "Origin": "http://app.test"}
	for _, c := range []struct {
		method, path string
		headers      map[string]string
		want         string
	}{
		{"GET", "/api/v1/things", nil, "deadline"},
		{"POST", "/api/v1/things", jsonPOST, "deadline"},
		{"POST", "/mcp", nil, "deadline"},
		{"GET", "/oauth/callback", nil, "none"},
		{"POST", "/api/unsubscribe", nil, "none"},
		{"GET", "/.well-known/oauth-protected-resource/mcp", nil, "none"},
	} {
		resp, body := do(t, c.method, srv.URL+c.path, c.headers)
		if resp.StatusCode != 200 || strings.TrimSpace(body) != c.want {
			t.Errorf("%s %s: %d %q, want %q", c.method, c.path, resp.StatusCode, body, c.want)
		}
	}
}
