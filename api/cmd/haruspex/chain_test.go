package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/mcp"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/web"
)

// These tests go through the real middleware chain (assemble) and need no
// database. What they check is lost or won in the wrappers around a handler,
// which a test of the handler alone cannot see.

const (
	chainIssuer   = "https://identity.test"
	chainAudience = "ethanswan:haruspex"
	chainResource = "http://app.test/mcp"
	chainOrigin   = "http://app.test"
)

// chain is the server's whole handler over an in-memory user store and a
// stand-in for identity's published keys.
type chain struct {
	t       *testing.T
	key     *ecdsa.PrivateKey
	users   *auth.MemoryUserStore
	handler http.Handler
}

// newChain wires the server's own routes plus whatever register adds. With
// mcpOps set, /mcp is served over that instead of the real operations.
func newChain(t *testing.T, mcpOps mcp.Operations, register func(*http.ServeMux), mods ...func(*config.Config)) *chain {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	point, err := key.PublicKey.Bytes() // 0x04, then X and Y
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "kid": "k1", "use": "sig", "alg": "ES256",
			"x": b64(point[1:33]), "y": b64(point[33:]),
		}}})
	}))
	t.Cleanup(identity.Close)

	dist := t.TempDir()
	for name, content := range map[string]string{
		"index.html": "<!doctype html><title>Haruspex</title>", "favicon.ico": "\x00\x00\x01\x00", "assets/index-abc123.js": "console.log(1)",
	} {
		full := filepath.Join(dist, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := config.Config{
		IDPBaseURL: identity.URL, IDPPublicURL: chainIssuer, IDPAudience: chainAudience,
		MCPResourceURL: chainResource, AppBaseURL: chainOrigin, JWTSecret: testJWTSecret,
	}
	for _, mod := range mods {
		mod(&cfg)
	}
	users := auth.NewMemoryUserStore()
	d := Deps{Config: cfg, Auth: auth.New(auth.Options{Config: cfg, Users: users})}
	t.Cleanup(d.Auth.Wait)
	mux := http.NewServeMux()
	if mcpOps != nil {
		d.Auth.Register(mux)
		mcp.Register(mux, mcp.Options{Config: cfg, Ops: mcpOps, Auth: d.Auth})
	} else {
		Routes(mux, d)
	}
	if register != nil {
		register(mux)
	}
	return &chain{t: t, key: key, users: users, handler: assemble(mux, d, web.New(dist).WithPolicy(nil, nil, nil))}
}

func (c *chain) addUser(sub string, admin bool) ops.User {
	return c.users.Add(ops.User{Name: "Name of " + sub, Email: sub + "@example.com", IsAdmin: admin, IDPUserID: &sub})
}

// token is an access token identity would sign for sub.
func (c *chain) token(sub, audience, scope string) string {
	c.t.Helper()
	part := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			c.t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	now := time.Now().Unix()
	input := part(map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": "k1"}) + "." + part(map[string]any{
		"iss": chainIssuer, "aud": []string{audience}, "sub": sub, "client_id": "client-1",
		"scope": scope, "iat": now, "exp": now + 3600, "jti": "jti-" + sub,
	})
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, c.key, sum[:])
	if err != nil {
		c.t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (c *chain) do(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, chainOrigin+path, strings.NewReader(body))
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	return rec
}

const toolsListBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

func mcpHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + token, "Content-Type": "application/json",
		"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-03-26",
	}
}

// Every response carries the same three security headers whatever wrote it:
// a page, a file, the API, a refusal, a 404, a redirect, /mcp, or the
// recovery from a panic.
func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	captureRequestLog(t) // the panic's stack, kept out of the test output
	for _, env := range []struct{ nodeEnv, hsts string }{
		{"production", "max-age=31536000"},
		{"", ""},
		{"development", ""},
	} {
		c := newChain(t, nil, func(mux *http.ServeMux) {
			mux.HandleFunc("GET /api/v1/panics", func(http.ResponseWriter, *http.Request) { panic("boom") })
		}, func(cfg *config.Config) { cfg.NodeEnv = env.nodeEnv })
		c.addUser("member", false)
		mcpToken := c.token("member", chainResource, "haruspex:read")

		for _, r := range []struct {
			name, method, path string
			headers            map[string]string
			body               string
			status             int
		}{
			{"the page", "GET", "/", nil, "", 200},
			{"a client-side route", "GET", "/unsubscribe?t=token", nil, "", 200},
			{"a hashed file", "GET", "/assets/index-abc123.js", nil, "", 200},
			{"an icon", "GET", "/favicon.ico", nil, "", 200},
			{"a missing hashed file", "GET", "/assets/gone.js", nil, "", 404},
			{"a page with the wrong method", "POST", "/", nil, "", 405},
			{"health", "GET", "/api/health", nil, "", 200},
			{"the API", "GET", "/api/v1/me", nil, "", 200},
			{"an API 401", "GET", "/api/v1/categories", nil, "", 401},
			{"an API 404", "GET", "/api/v1/nope", nil, "", 404},
			{"an API 405", "DELETE", "/api/health", nil, "", 405},
			{"a cross-site refusal", "POST", "/api/v1/logout", nil, "", 403},
			{"a panic", "GET", "/api/v1/panics", nil, "", 500},
			{"a refused unsubscribe", "POST", "/api/unsubscribe", nil, "", 400},
			{"the redirect to sign in", "GET", "/oauth/login", nil, "", 307},
			{"the mux's path-cleaning redirect", "GET", "/api//health", nil, "", 307},
			{"/mcp without a token", "POST", "/mcp", nil, "", 401},
			{"/mcp", "POST", "/mcp", mcpHeaders(mcpToken), toolsListBody, 200},
			{"the MCP metadata", "GET", "/.well-known/oauth-protected-resource/mcp", nil, "", 200},
		} {
			rec := c.do(r.method, r.path, r.body, r.headers)
			if rec.Code != r.status {
				t.Errorf("%s: status %d, want %d (%s)", r.name, rec.Code, r.status, rec.Body.String())
			}
			for name, want := range map[string]string{
				"X-Content-Type-Options": "nosniff", "Referrer-Policy": "same-origin", "Strict-Transport-Security": env.hsts,
			} {
				if got := strings.Join(rec.Header().Values(name), " | "); got != want {
					t.Errorf("NODE_ENV=%q, %s: %s = %q, want %q", env.nodeEnv, r.name, name, got, want)
				}
			}
			// With nosniff a browser believes the declared type, so a body
			// must never go out without one.
			if rec.Body.Len() > 0 && rec.Header().Get("Content-Type") == "" {
				t.Errorf("%s: a body with no Content-Type", r.name)
			}
		}
	}
}

// captureRequestLog collects the default logger's lines for one test.
func captureRequestLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	// One handler for both streams, so its lock covers the buffer.
	slog.SetDefault(slog.New(httpx.NewLogHandler(&buf, &buf, slog.LevelInfo)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// requestLine is the attributes of the one "HTTP request" line in logs.
func requestLine(t *testing.T, logs *bytes.Buffer) (attrs map[string]any, line string) {
	t.Helper()
	for _, l := range strings.Split(logs.String(), "\n") {
		if _, context, ok := strings.Cut(l, ": HTTP request | "); ok {
			if attrs != nil {
				t.Fatalf("more than one request line:\n%s", logs)
			}
			if err := json.Unmarshal([]byte(context), &attrs); err != nil {
				t.Fatalf("%v in %q", err, l)
			}
			line = l
		}
	}
	if attrs == nil {
		t.Fatalf("no request line in:\n%s", logs)
	}
	return attrs, line
}

// The request line names who acted, by id alone: the effective user, and
// the admin behind them when there is one. Bearer callers count too, on
// /api/v1 and on /mcp.
func TestTheRequestLogNamesTheActingAndTheRealUser(t *testing.T) {
	logs := captureRequestLog(t)
	c := newChain(t, nil, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/v1/panics", func(http.ResponseWriter, *http.Request) { panic("boom") })
	})
	admin, member := c.addUser("admin", true), c.addUser("member", false)
	adminToken := c.token("admin", chainAudience, "")
	adminSession := map[string]string{"Cookie": "token=" + adminToken}

	start := c.do("POST", "/api/v1/impersonation", `{"user_id":2}`, map[string]string{
		"Cookie": "token=" + adminToken, "Content-Type": "application/json", "Origin": chainOrigin,
	})
	if start.Code != 204 {
		t.Fatalf("starting an impersonation: %d %s", start.Code, start.Body.String())
	}
	impersonate, _, _ := strings.Cut(start.Header().Get("Set-Cookie"), ";")
	impersonating := map[string]string{"Cookie": "token=" + adminToken + "; " + impersonate}
	mismatched := map[string]string{"Cookie": impersonating["Cookie"], "Haruspex-Account": "someone else"}

	memberBearer := c.token("member", chainResource, "haruspex:read")
	for _, r := range []struct {
		name, method, path string
		headers            map[string]string
		body               string
		status             int
		userID, realUserID any // nil = must be absent
	}{
		{"nobody", "GET", "/api/v1/me", nil, "", 200, nil, nil},
		{"a session", "GET", "/api/v1/me", adminSession, "", 200, admin.ID, nil},
		{"impersonating", "GET", "/api/v1/me", impersonating, "", 200, member.ID, admin.ID},
		{"impersonating, refused", "GET", "/api/v1/nope", impersonating, "", 404, member.ID, admin.ID},
		{"impersonating, and the handler panics", "GET", "/api/v1/panics", impersonating, "", 500, member.ID, admin.ID},
		{"impersonating, refused as the wrong account", "GET", "/api/v1/me", mismatched, "", 409, member.ID, admin.ID},
		{"a bearer token on the API", "GET", "/api/v1/me", map[string]string{"Authorization": "Bearer " + memberBearer}, "", 200, member.ID, nil},
		{"a bearer token on /mcp", "POST", "/mcp", mcpHeaders(memberBearer), toolsListBody, 200, member.ID, nil},
		{"a bearer token /mcp refuses for its scope", "POST", "/mcp", mcpHeaders(memberBearer),
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_prop","arguments":{"text":"x","personal":true}}}`, 403, member.ID, nil},
		{"/mcp without a token", "POST", "/mcp", nil, toolsListBody, 401, nil, nil},
	} {
		t.Run(r.name, func(t *testing.T) {
			logs.Reset()
			rec := c.do(r.method, r.path, r.body, r.headers)
			if rec.Code != r.status {
				t.Fatalf("status %d, want %d (%s)", rec.Code, r.status, rec.Body.String())
			}
			attrs, line := requestLine(t, logs)
			for name, want := range map[string]any{"userId": r.userID, "realUserId": r.realUserID} {
				got, present := attrs[name]
				if want == nil && present {
					t.Errorf("%s = %v, want none", name, got)
				}
				if id, ok := want.(int64); ok && got != float64(id) {
					t.Errorf("%s = %v, want %d", name, got, id)
				}
			}
			for _, secret := range []string{"example.com", "Name of", adminToken, memberBearer, "impersonate"} {
				if strings.Contains(line, secret) {
					t.Errorf("the request line contains %q: %s", secret, line)
				}
			}
		})
	}
}

// slowProp answers list_categories at once and holds get_prop until release
// is closed.
type slowProp struct {
	mcp.Operations
	release chan struct{}
}

func (slowProp) ListCategories(context.Context, *ops.Caller) ([]ops.Category, error) {
	return []ops.Category{{ID: 1, Name: "Politics"}}, nil
}

func (s slowProp) GetProp(ctx context.Context, _ *ops.Caller, _ int64) (*ops.PropWithOptions, error) {
	select {
	case <-s.release:
	case <-ctx.Done():
	}
	return nil, ops.NotFound("gone")
}

// An event the MCP server sends reaches the client when it is sent, not
// when the whole reply ends: every wrapper between the SDK and the
// connection must pass its flush on. Here a batch holds a quick call and one
// that does not finish until the quick one's answer has been read.
func TestMCPEventsAreFlushedThroughTheWholeChain(t *testing.T) {
	captureRequestLog(t)
	slow := slowProp{release: make(chan struct{})}
	c := newChain(t, slow, nil)
	c.addUser("member", false)
	srv := httptest.NewServer(c.handler)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/mcp", strings.NewReader(`[
		{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_categories","arguments":{}}},
		{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_prop","arguments":{"prop_id":9}}}]`))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range mcpHeaders(c.token("member", chainResource, "haruspex:read")) {
		req.Header.Set(name, value)
	}

	// Headers and the first event both have to arrive while get_prop waits.
	early := make(chan string, 1)
	rest := make(chan string, 1)
	go func() {
		defer close(early)
		defer close(rest)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		lines := bufio.NewScanner(resp.Body)
		for seen := 0; lines.Scan(); {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				if seen++; seen == 1 {
					early <- data
				} else {
					rest <- data
				}
			}
		}
	}()
	select {
	case data := <-early:
		if !strings.Contains(data, "Politics") {
			t.Errorf("first event = %s, want the quick call's answer", data)
		}
	case <-time.After(3 * time.Second):
		t.Error("the first event was held back until the whole reply was done")
	}
	close(slow.release)
	if data := <-rest; !t.Failed() && !strings.Contains(data, `"id":2`) {
		t.Errorf("second event = %s, want the slow call's answer", data)
	}
}
