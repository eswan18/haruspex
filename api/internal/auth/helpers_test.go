package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// The fixed world the tests live in. The issuer is deliberately NOT the fake
// IdP's own address: tokens name the public URL, keys and token calls go to
// the base URL (trap T6), and a test that confused the two would fail.
const (
	testIssuer       = "https://identity.test"
	testAudience     = "ethanswan:haruspex"
	testResource     = "https://haruspex.test/mcp"
	testBase         = "https://haruspex.test"
	testJWTSecret    = "impersonation-secret-value"
	testClientID     = "haruspex-client"
	testClientSecret = "client-secret-value"
	testMetadataURL  = "https://haruspex.test/.well-known/oauth-protected-resource/mcp"
)

// clock is a settable time source shared by the service and the fake IdP.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock {
	return &clock{t: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type profile struct {
	Email, Username, GivenName, FamilyName, Picture string
}

type tokenRequest struct {
	Form   url.Values
	Body   string
	Header http.Header
}

// fakeIDP stands in for identity: it serves the JWKS, the token endpoint
// (code exchange with PKCE, and single-use refresh tokens with reuse
// detection, like the real one) and userinfo, and signs ES256 tokens.
type fakeIDP struct {
	t     *testing.T
	srv   *httptest.Server
	clock *clock

	mu  sync.Mutex
	key *ecdsa.PrivateKey
	kid string
	// published is what the JWKS endpoint serves; rotate changes the signing
	// key and this together or separately.
	published []jwk
	// jwksOverride, when set, answers the JWKS request instead.
	jwksOverride http.HandlerFunc
	jwksHits     int
	// tokenOverride, when set, answers a token request instead. It runs
	// after the request is recorded.
	tokenOverride func(w http.ResponseWriter, form url.Values)
	tokenRequests []tokenRequest
	refreshCalls  int
	refreshDelay  time.Duration
	// userinfoOverride, when set, answers userinfo.
	userinfoOverride http.HandlerFunc
	userinfoAuth     []string

	profiles      map[string]profile // by sub
	codes         map[string]authCode
	refreshTokens map[string]*refreshGrant
	reuseDetected bool
	rotateRefresh bool
	accessTTL     int
	serial        int
	// accessMods are applied to the claims of tokens the token endpoint
	// issues.
	accessMods []func(header, claims map[string]any)
}

type authCode struct {
	sub, challenge, redirectURI string
}

type refreshGrant struct {
	sub   string
	spent bool
}

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
	Kid string `json:"kid,omitempty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	N   string `json:"n,omitempty"`
	E   string `json:"e,omitempty"`
}

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func publicJWK(key *ecdsa.PrivateKey, kid string) jwk {
	b64 := base64.RawURLEncoding.EncodeToString
	return jwk{
		Kty: "EC", Crv: "P-256", Kid: kid, Use: "sig", Alg: "ES256",
		X: b64(key.X.FillBytes(make([]byte, 32))), Y: b64(key.Y.FillBytes(make([]byte, 32))),
	}
}

func newFakeIDP(t *testing.T, c *clock) *fakeIDP {
	t.Helper()
	f := &fakeIDP{
		t: t, clock: c, key: newKey(t), kid: "key-1",
		profiles: map[string]profile{}, codes: map[string]authCode{}, refreshTokens: map[string]*refreshGrant{},
		rotateRefresh: true, accessTTL: 3600,
	}
	f.published = []jwk{publicJWK(f.key, f.kid)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", f.serveJWKS)
	mux.HandleFunc("POST /oauth/token", f.serveToken)
	mux.HandleFunc("GET /oauth/userinfo", f.serveUserinfo)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIDP) serveJWKS(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.jwksHits++
	override := f.jwksOverride
	keys := append([]jwk(nil), f.published...)
	f.mu.Unlock()
	if override != nil {
		override(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}

func (f *fakeIDP) hits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.jwksHits
}

func (f *fakeIDP) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshCalls
}

func (f *fakeIDP) requests() []tokenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tokenRequest(nil), f.tokenRequests...)
}

// rotate replaces the signing key. publish says whether the JWKS shows the
// new key yet.
func (f *fakeIDP) rotate(kid string, publish bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.key = newKey(f.t)
	f.kid = kid
	if publish {
		f.published = []jwk{publicJWK(f.key, kid)}
	}
}

func (f *fakeIDP) publishCurrent() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.published = []jwk{publicJWK(f.key, f.kid)}
}

func oauthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": "refused"})
}

func (f *fakeIDP) serveToken(w http.ResponseWriter, r *http.Request) {
	raw := new(bytes.Buffer)
	_, _ = raw.ReadFrom(r.Body)
	form, _ := url.ParseQuery(raw.String())

	f.mu.Lock()
	f.tokenRequests = append(f.tokenRequests, tokenRequest{Form: form, Body: raw.String(), Header: r.Header.Clone()})
	isRefresh := form.Get("grant_type") == "refresh_token"
	if isRefresh {
		f.refreshCalls++
	}
	delay := f.refreshDelay
	override := f.tokenOverride
	f.mu.Unlock()

	if isRefresh && delay > 0 {
		time.Sleep(delay)
	}
	if override != nil {
		override(w, form)
		return
	}
	if form.Get("client_id") != testClientID || form.Get("client_secret") != testClientSecret {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	var sub string
	switch form.Get("grant_type") {
	case "authorization_code":
		code, ok := f.codes[form.Get("code")]
		delete(f.codes, form.Get("code"))
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if !ok || code.redirectURI != form.Get("redirect_uri") ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != code.challenge {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		sub = code.sub
	case "refresh_token":
		grant, ok := f.refreshTokens[form.Get("refresh_token")]
		if !ok {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		if grant.spent {
			// The real identity revokes the whole sign-in here.
			f.reuseDetected = true
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		grant.spent = true
		sub = grant.sub
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}

	out := map[string]any{
		"access_token": f.signLocked(f.sessionParts(sub, f.accessMods...)),
		"token_type":   "Bearer",
		"expires_in":   f.accessTTL,
		"scope":        "openid profile email",
		"id_token":     "an-id-token-that-is-never-used",
	}
	if form.Get("grant_type") == "authorization_code" || f.rotateRefresh {
		out["refresh_token"] = f.newRefreshTokenLocked(sub)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeIDP) newRefreshTokenLocked(sub string) string {
	f.serial++
	// Characters a cookie cannot carry raw, to exercise the encoding.
	token := fmt.Sprintf("rt+%d/%s==", f.serial, sub)
	f.refreshTokens[token] = &refreshGrant{sub: sub}
	return token
}

// newRefreshToken mints a live refresh token for sub.
func (f *fakeIDP) newRefreshToken(sub string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.newRefreshTokenLocked(sub)
}

// issueCode plays the part of identity's authorize page: the user has signed
// in there, and this is the code it would send back.
func (f *fakeIDP) issueCode(sub, challenge, redirectURI string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.serial++
	code := fmt.Sprintf("code-%d", f.serial)
	f.codes[code] = authCode{sub: sub, challenge: challenge, redirectURI: redirectURI}
	return code
}

func (f *fakeIDP) serveUserinfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.userinfoAuth = append(f.userinfoAuth, r.Header.Get("Authorization"))
	override := f.userinfoOverride
	f.mu.Unlock()
	if override != nil {
		override(w, r)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	sub := unverifiedSub(token)
	f.mu.Lock()
	p := f.profiles[sub]
	f.mu.Unlock()
	out := map[string]any{"sub": sub}
	if p.GivenName != "" {
		out["given_name"] = p.GivenName
	}
	if p.FamilyName != "" {
		out["family_name"] = p.FamilyName
	}
	if p.Picture != "" {
		out["picture"] = p.Picture
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func unverifiedSub(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(payload, &claims)
	return claims.Sub
}

// tokenMod edits a token's header or claims before it is signed. Deleting a
// key removes the member.
type tokenMod = func(header, claims map[string]any)

func claim(name string, value any) tokenMod {
	return func(_, claims map[string]any) { claims[name] = value }
}

func noClaim(name string) tokenMod {
	return func(_, claims map[string]any) { delete(claims, name) }
}

func header(name string, value any) tokenMod {
	return func(h, _ map[string]any) { h[name] = value }
}

func noHeader(name string) tokenMod {
	return func(h, _ map[string]any) { delete(h, name) }
}

// sessionParts is the header and claims of a web-login access token as
// identity mints it (platform.md section 5.2).
func (f *fakeIDP) sessionParts(sub string, mods ...tokenMod) (map[string]any, map[string]any) {
	now := f.clock.Now().Unix()
	p := f.profiles[sub]
	h := map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": f.kid}
	c := map[string]any{
		"iss": testIssuer, "aud": []string{testAudience}, "sub": sub, "client_id": testClientID,
		"scope": "openid profile email", "email_verified": true,
		"exp": now + int64(f.accessTTL), "iat": now, "jti": fmt.Sprintf("jti-%d-%d", now, f.serial),
	}
	if p.Email != "" {
		c["email"] = p.Email
	}
	if p.Username != "" {
		c["username"] = p.Username
	}
	for _, m := range mods {
		m(h, c)
	}
	return h, c
}

// sessionToken mints a web-login access token for sub.
func (f *fakeIDP) sessionToken(sub string, mods ...tokenMod) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.signLocked(f.sessionParts(sub, mods...))
}

// bearerToken mints an MCP access token for sub with the given scope.
func (f *fakeIDP) bearerToken(sub, scope string, mods ...tokenMod) string {
	all := append([]tokenMod{
		claim("aud", []string{testResource}), claim("scope", scope), claim("client_id", "mcp-client-1"),
	}, mods...)
	return f.sessionToken(sub, all...)
}

func (f *fakeIDP) signLocked(h, c map[string]any) string {
	return signES256(f.t, f.key, h, c)
}

func b64JSON(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// signES256 builds a compact JWS by hand so tests control every byte of the
// header.
func signES256(t testing.TB, key *ecdsa.PrivateKey, h, c map[string]any) string {
	t.Helper()
	input := b64JSON(t, h) + "." + b64JSON(t, c)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// signHS256 signs with a shared secret: the algorithm-confusion attack uses
// the server's PUBLIC key as that secret.
func signHS256(t testing.TB, secret []byte, h, c map[string]any) string {
	t.Helper()
	input := b64JSON(t, h) + "." + b64JSON(t, c)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// app is a Service wired the way cmd/haruspex wires it, over a fake IdP and
// an in-memory user store.
type app struct {
	t       *testing.T
	svc     *Service
	users   *MemoryUserStore
	idp     *fakeIDP
	clock   *clock
	cfg     config.Config
	handler http.Handler
}

func baseConfig(idpURL string) config.Config {
	return config.Config{
		IDPBaseURL: idpURL, IDPPublicURL: testIssuer,
		IDPClientID: testClientID, IDPClientSecret: config.Secret(testClientSecret),
		IDPAudience: testAudience, MCPResourceURL: testResource, AppBaseURL: testBase,
		JWTSecret: config.Secret(testJWTSecret), Env: "staging",
	}
}

func newApp(t *testing.T, mods ...func(*config.Config)) *app {
	t.Helper()
	c := newClock()
	idp := newFakeIDP(t, c)
	cfg := baseConfig(idp.srv.URL)
	for _, m := range mods {
		m(&cfg)
	}
	users := NewMemoryUserStore()
	svc := New(Options{Config: cfg, Users: users, Now: c.Now, HTTPClient: idp.srv.Client()})
	t.Cleanup(svc.Wait)
	return &app{t: t, svc: svc, users: users, idp: idp, clock: c, cfg: cfg, handler: wire(svc, cfg)}
}

// wire reproduces cmd/haruspex/server.go: the cross-site check, with bearer
// requests exempt, around the session middleware, around the routes, for
// paths under /api/v1/ only.
func wire(svc *Service, cfg config.Config) http.Handler {
	mux := http.NewServeMux()
	svc.Register(mux)
	// Stand-ins for other packages' endpoints, to see what they would see.
	mux.HandleFunc("/api/v1/echo", func(w http.ResponseWriter, r *http.Request) {
		caller := httpx.CallerFrom(r.Context())
		out := map[string]any{"anonymous": caller.Anonymous()}
		if !caller.Anonymous() {
			out["user_id"] = caller.User.ID
			out["is_admin"] = caller.IsAdmin()
			out["bearer"] = caller.Bearer
			out["scopes"] = caller.Scopes
			out["view"] = caller.EffectiveView()
			out["impersonated"] = caller.Impersonated()
			if real, ok := caller.RealUser(); ok {
				out["real_user_id"] = real.ID
			}
		}
		httpx.WriteJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { httpx.NotFound(w, r) })

	crossSite := httpx.CrossSite{AllowedOrigin: cfg.AppBaseURL, Exempt: HasAuthorization}
	guarded := crossSite.Middleware(svc.Middleware(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			guarded.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// reqOpt adjusts a test request.
type reqOpt func(*http.Request)

func withCookie(name, value string) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: encodeURIComponent(value)}) }
}

func withHeader(name, value string) reqOpt {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func withBearer(token string) reqOpt { return withHeader("Authorization", "Bearer "+token) }

func withBody(body string) reqOpt {
	return func(r *http.Request) {
		r.Body = http.NoBody
		if body != "" {
			r.Body = readCloser{strings.NewReader(body)}
			r.ContentLength = int64(len(body))
		}
	}
}

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

// sameOrigin makes a non-GET request look like the frontend's own.
func sameOrigin() reqOpt {
	return func(r *http.Request) {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", testBase)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
}

func (a *app) do(method, target string, opts ...reqOpt) *httptest.ResponseRecorder {
	a.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	a.handler.ServeHTTP(rec, req)
	return rec
}

// addUser stores a user whose identity subject is sub, with a matching
// profile at the fake IdP.
func (a *app) addUser(sub string, mods ...func(*ops.User)) ops.User {
	a.t.Helper()
	u := ops.User{Name: "User " + sub, Email: sub + "@example.com", IDPUserID: &sub}
	for _, m := range mods {
		m(&u)
	}
	stored := a.users.Add(u)
	a.idp.mu.Lock()
	a.idp.profiles[sub] = profile{Email: stored.Email, Username: deref(stored.Username)}
	a.idp.mu.Unlock()
	return stored
}

func admin(u *ops.User) { u.IsAdmin = true }

func deactivated(u *ops.User) {
	t := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	u.DeactivatedAt = &t
}

// setCookieHeaders returns the response's Set-Cookie lines by cookie name.
// A name set twice fails the test: no handler here should do that.
func setCookieHeaders(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, line := range rec.Header().Values("Set-Cookie") {
		name, _, _ := strings.Cut(line, "=")
		if _, dup := out[name]; dup {
			t.Fatalf("cookie %s set twice: %v", name, rec.Header().Values("Set-Cookie"))
		}
		out[name] = line
	}
	return out
}

// cookieLine is the exact Set-Cookie line for a cookie with the shared
// attributes: Path=/, HttpOnly, SameSite=Lax, and Secure only in production.
func cookieLine(name, value string, maxAge int, secure bool) string {
	line := name + "=" + encodeURIComponent(value) + "; Path=/"
	if maxAge != 0 || value == "" {
		line += fmt.Sprintf("; Max-Age=%d", maxAge)
	}
	line += "; HttpOnly"
	if secure {
		line += "; Secure"
	}
	return line + "; SameSite=Lax"
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a JSON object: %v: %s", err, rec.Body.String())
	}
	return out
}

// wantError asserts the error envelope.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code ops.Code, message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	want := fmt.Sprintf(`{"error":{"code":%q,"message":%q}}`, string(code), message)
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("body = %s\nwant   %s", got, want)
	}
}

// captureLogs sends everything logged during the test to a buffer.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buf
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// rawSignature signs an arbitrary signing input with the IdP's current key.
func rawSignature(t testing.TB, f *fakeIDP, input string) string {
	t.Helper()
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, f.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return base64.RawURLEncoding.EncodeToString(sig)
}

// Config and recorder are short names for the tests.
type (
	Config   = config.Config
	recorder = httptest.ResponseRecorder
)

// cookieValueOf decodes a response cookie's value as the request side does.
func cookieValueOf(t testing.TB, c *http.Cookie) string {
	t.Helper()
	v, err := url.PathUnescape(c.Value)
	if err != nil {
		t.Fatalf("cookie %s has an undecodable value", c.Name)
	}
	return v
}
