package mcp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// The fixed world of the HTTP-level tests. The issuer is deliberately not
// the stand-in identity's own address: tokens name the public URL and keys
// come from the base URL, as in production.
const (
	testIssuer      = "https://identity.test"
	testResource    = "https://haruspex.test/mcp"
	testBaseURL     = "https://haruspex.test"
	testMetadataURL = "https://haruspex.test/.well-known/oauth-protected-resource/mcp"
	testKeyID       = "key-1"

	bothScopes = "haruspex:read haruspex:write"
)

var ctx = context.Background()

// identity stands in for the identity provider: it serves an ES256 JWKS,
// and can be told to fail.
type identity struct {
	srv *httptest.Server
	key *ecdsa.PrivateKey

	mu sync.Mutex
	// override, when set, answers the JWKS request instead.
	override http.HandlerFunc
}

// fail makes the JWKS answer with h from now on.
func (id *identity) fail(h http.HandlerFunc) {
	id.mu.Lock()
	defer id.mu.Unlock()
	id.override = h
}

func newIdentity(t *testing.T) *identity {
	t.Helper()
	id := &identity{key: newKey(t)}
	id.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		id.mu.Lock()
		override := id.override
		id.mu.Unlock()
		if override != nil {
			override(w, r)
			return
		}
		b64 := base64.RawURLEncoding.EncodeToString
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "kid": testKeyID, "use": "sig", "alg": "ES256",
			"x": b64(id.key.X.FillBytes(make([]byte, 32))), "y": b64(id.key.Y.FillBytes(make([]byte, 32))),
		}}})
	}))
	t.Cleanup(id.srv.Close)
	return id
}

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// claimsFor are identity's access-token claims for sub: ES256, typ at+jwt,
// the MCP resource as audience.
func claimsFor(sub, scope string) (header, claims map[string]any) {
	now := time.Now().Unix()
	header = map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": testKeyID}
	claims = map[string]any{
		"iss": testIssuer, "aud": []string{testResource}, "sub": sub, "client_id": "client-1",
		"scope": scope, "exp": now + 3600, "iat": now, "jti": "jti-" + sub + scope,
	}
	return header, claims
}

// token mints a token for sub with scope, after applying mods to the
// header and claims.
func (id *identity) token(t testing.TB, sub, scope string, mods ...func(header, claims map[string]any)) string {
	t.Helper()
	header, claims := claimsFor(sub, scope)
	for _, mod := range mods {
		mod(header, claims)
	}
	return signES256(t, id.key, header, claims)
}

func encodePart(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func signES256(t testing.TB, key *ecdsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	input := encodePart(t, header) + "." + encodePart(t, claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func signHS256(t testing.TB, secret []byte, header, claims map[string]any) string {
	t.Helper()
	input := encodePart(t, header) + "." + encodePart(t, claims)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// world is one test's /mcp: the real auth service against the stand-in
// identity, and this package's routes on a mux.
type world struct {
	t        *testing.T
	identity *identity
	auth     *auth.Service
	mux      *http.ServeMux
}

type worldOpts struct {
	// config overrides the defaults; zero fields keep them, except that
	// clear lists the variables to leave empty.
	clear       []string
	users       auth.UserStore
	ops         Operations
	suggestions SuggestionLister
	now         func() time.Time
	log         *slog.Logger
}

func newWorld(t *testing.T, o worldOpts) *world {
	t.Helper()
	id := newIdentity(t)
	cfg := config.Config{
		IDPBaseURL: id.srv.URL, IDPPublicURL: testIssuer, IDPAudience: "ethanswan:haruspex",
		MCPResourceURL: testResource, AppBaseURL: testBaseURL,
	}
	for _, name := range o.clear {
		switch name {
		case "MCP_RESOURCE_URL":
			cfg.MCPResourceURL = ""
		case "IDP_PUBLIC_URL":
			cfg.IDPPublicURL = ""
		case "APP_BASE_URL":
			cfg.AppBaseURL = ""
		default:
			t.Fatalf("unknown variable %s", name)
		}
	}
	if o.users == nil {
		o.users = auth.NewMemoryUserStore()
	}
	authSvc := auth.New(auth.Options{Config: cfg, Users: o.users, HTTPClient: id.srv.Client()})
	t.Cleanup(authSvc.Wait)
	mux := http.NewServeMux()
	Register(mux, Options{Config: cfg, Ops: o.ops, Auth: authSvc, Suggestions: o.suggestions, Now: o.now, Log: o.log})
	return &world{t: t, identity: id, auth: authSvc, mux: mux}
}

// do sends one request straight to the mux.
func (w *world) do(method, path, authorization, body string, headers ...string) *httptest.ResponseRecorder {
	w.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req)
	return rec
}

// legacyHeaders are what a 2025-11-25 client sends with a POST.
var legacyHeaders = []string{
	"Content-Type", "application/json",
	"Accept", "application/json, text/event-stream",
	"MCP-Protocol-Version", "2025-11-25",
}

// rpc posts one JSON-RPC message as a 2025-11-25 client would, with no
// initialize first (the server is stateless).
func (w *world) rpc(token, method string, params any) *httptest.ResponseRecorder {
	w.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		msg["params"] = params
	}
	body, err := json.Marshal(msg)
	if err != nil {
		w.t.Fatal(err)
	}
	return w.do("POST", "/mcp", "Bearer "+token, string(body), legacyHeaders...)
}

// sseData is the JSON of the single message in an event-stream reply.
func sseData(t testing.TB, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, body %s", ct, rec.Body.String())
	}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var msg map[string]any
			if err := json.Unmarshal([]byte(data), &msg); err != nil {
				t.Fatalf("event data %q: %v", data, err)
			}
			return msg
		}
	}
	t.Fatalf("no data line in %q", rec.Body.String())
	return nil
}

// wantResponse checks status, the exact body and every listed header.
// A header given as "" must be absent.
func wantResponse(t testing.TB, rec *httptest.ResponseRecorder, status int, body string, headers ...string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d (body %s)", rec.Code, status, rec.Body.String())
	}
	if got := rec.Body.String(); got != body {
		t.Errorf("body = %s\nwant   %s", got, body)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		name, want := headers[i], headers[i+1]
		got, present := rec.Header()[http.CanonicalHeaderKey(name)]
		switch {
		case want == "" && present:
			t.Errorf("%s = %q, want none", name, got)
		case want != "" && (len(got) != 1 || got[0] != want):
			t.Errorf("%s = %q\nwant %q", name, got, want)
		}
	}
}

// bearerClient is an HTTP client that adds the Authorization header.
func bearerClient(token string) *http.Client {
	return &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// connect opens a Go SDK client session against srv with token, speaking
// protocolVersion ("" for the client's latest).
func connect(t testing.TB, srv *httptest.Server, token, protocolVersion string) *mcpsdk.ClientSession {
	t.Helper()
	return connectWith(t, srv, bearerClient(token), protocolVersion)
}

func connectWith(t testing.TB, srv *httptest.Server, httpClient *http.Client, protocolVersion string) *mcpsdk.ClientSession {
	t.Helper()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	transport := &mcpsdk.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: httpClient, MaxRetries: -1}
	var opts *mcpsdk.ClientSessionOptions
	if protocolVersion != "" {
		opts = &mcpsdk.ClientSessionOptions{ProtocolVersion: protocolVersion}
	}
	session, err := client.Connect(ctx, transport, opts)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// logBuffer captures everything logged through slog.Default for the test.
func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&lockedWriter{w: &buf}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// user is an ops.User for the in-memory store.
func user(sub string, admin bool) ops.User {
	return ops.User{Name: "User " + sub, Email: sub + "@example.com", IsAdmin: admin, IDPUserID: &sub}
}
