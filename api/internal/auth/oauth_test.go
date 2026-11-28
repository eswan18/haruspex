package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func location(rec *httptest.ResponseRecorder) string { return rec.Header().Get("Location") }

func responseCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return cookieValueOf(t, c)
		}
	}
	t.Fatalf("no %s cookie in %v", name, rec.Header().Values("Set-Cookie"))
	return ""
}

// Ported from app/oauth/login/route.test.ts.
func TestOAuthLogin(t *testing.T) {
	t.Run("stores state, verifier and return URL in short-lived httpOnly cookies and redirects to the IdP", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("GET", "/oauth/login?returnUrl=/competitions/3")
		if rec.Code != 307 {
			t.Fatalf("status = %d", rec.Code)
		}
		state := responseCookie(t, rec, "oauth_state")
		verifier := responseCookie(t, rec, "oauth_code_verifier")
		if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(state) {
			t.Fatalf("state = %q, want 64 hex characters", state)
		}
		if !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(verifier) {
			t.Fatalf("verifier = %q, want 128 hex characters", verifier)
		}
		want := []string{
			cookieLine("oauth_state", state, 600, false),
			cookieLine("oauth_code_verifier", verifier, 600, false),
			cookieLine("oauth_return_url", "/competitions/3", 600, false),
		}
		if got := rec.Header().Values("Set-Cookie"); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("Set-Cookie = %q\nwant         %q", got, want)
		}

		sum := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if len(challenge) != 43 {
			t.Fatalf("challenge length = %d", len(challenge))
		}
		// The browser goes to IDP_PUBLIC_URL, never the in-cluster address,
		// with the parameters in the old order and encoding.
		wantLocation := testIssuer + "/oauth/authorize?response_type=code&client_id=" + testClientID +
			"&redirect_uri=https%3A%2F%2Fharuspex.test%2Foauth%2Fcallback&scope=openid+profile+email&state=" + state +
			"&code_challenge=" + challenge + "&code_challenge_method=S256"
		if location(rec) != wantLocation {
			t.Fatalf("Location = %q\nwant       %q", location(rec), wantLocation)
		}
		if strings.Contains(location(rec), a.idp.srv.URL) || strings.Contains(location(rec), testClientSecret) ||
			strings.Contains(location(rec), verifier) {
			t.Fatal("the authorize URL leaks the internal address, the client secret or the verifier")
		}
	})

	t.Run("state and verifier differ on every call", func(t *testing.T) {
		a := newApp(t)
		first, second := a.do("GET", "/oauth/login"), a.do("GET", "/oauth/login")
		if responseCookie(t, first, "oauth_state") == responseCookie(t, second, "oauth_state") ||
			responseCookie(t, first, "oauth_code_verifier") == responseCookie(t, second, "oauth_code_verifier") {
			t.Fatal("values repeated")
		}
	})

	t.Run("marks cookies secure in production", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.NodeEnv = "production" })
		lines := setCookieHeaders(t, a.do("GET", "/oauth/login"))
		for _, name := range []string{"oauth_state", "oauth_code_verifier", "oauth_return_url"} {
			if !strings.HasSuffix(lines[name], "; Max-Age=600; HttpOnly; Secure; SameSite=Lax") {
				t.Errorf("%s = %q", name, lines[name])
			}
		}
	})

	t.Run("defaults returnUrl to /", func(t *testing.T) {
		a := newApp(t)
		if got := responseCookie(t, a.do("GET", "/oauth/login"), "oauth_return_url"); got != "/" {
			t.Fatalf("oauth_return_url = %q", got)
		}
	})

	for _, value := range []string{"https://evil.example/", "//evil.example/", "/%5Cevil.example"} {
		t.Run("stores / instead of the off-site returnUrl "+value, func(t *testing.T) {
			a := newApp(t)
			rec := a.do("GET", "/oauth/login?returnUrl="+value)
			if got := responseCookie(t, rec, "oauth_return_url"); got != "/" {
				t.Fatalf("oauth_return_url = %q", got)
			}
		})
	}

	t.Run("uses APP_BASE_URL for redirect_uri when set", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.AppBaseURL = "https://public.example" })
		rec := a.do("GET", "http://localhost:3000/oauth/login")
		if got := queryOf(t, location(rec)).Get("redirect_uri"); got != "https://public.example/oauth/callback" {
			t.Fatalf("redirect_uri = %q", got)
		}
	})

	t.Run("uses the request origin for redirect_uri when APP_BASE_URL is unset", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.AppBaseURL = "" })
		rec := a.do("GET", "http://localhost:3000/oauth/login")
		if got := queryOf(t, location(rec)).Get("redirect_uri"); got != "http://localhost:3000/oauth/callback" {
			t.Fatalf("redirect_uri = %q", got)
		}
	})

	t.Run("redirects to /login?error=Failed+to+start+login when the random source fails", func(t *testing.T) {
		c := newClock()
		idp := newFakeIDP(t, c)
		cfg := baseConfig(idp.srv.URL)
		svc := New(Options{Config: cfg, Users: NewMemoryUserStore(), Now: c.Now, Random: failingReader{}})
		rec := httptest.NewRecorder()
		wire(svc, cfg).ServeHTTP(rec, httptest.NewRequest("GET", "/oauth/login", nil))
		if rec.Code != 307 || location(rec) != "https://haruspex.test/login?error=Failed+to+start+login" {
			t.Fatalf("status %d Location %q", rec.Code, location(rec))
		}
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("cookies were set")
		}
	})

	t.Run("builds the failure redirect from the request origin when APP_BASE_URL is unset", func(t *testing.T) {
		c := newClock()
		idp := newFakeIDP(t, c)
		cfg := baseConfig(idp.srv.URL)
		cfg.AppBaseURL = ""
		svc := New(Options{Config: cfg, Users: NewMemoryUserStore(), Now: c.Now, Random: failingReader{}})
		rec := httptest.NewRecorder()
		wire(svc, cfg).ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost:3000/oauth/login", nil))
		if location(rec) != "http://localhost:3000/login?error=Failed+to+start+login" {
			t.Fatalf("Location %q", location(rec))
		}
	})
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func queryOf(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

// The return-path vectors of platform.md section 3.4, through the real
// handlers at both ends: /oauth/login must store the safe path, and
// /oauth/callback must redirect there even if the cookie was tampered with.
var returnPathVectors = []struct{ in, want string }{
	{"/", "/"},
	{"/competitions/3", "/competitions/3"},
	{"/props?status=open&page=2", "/props?status=open&page=2"},
	{"/help#scoring", "/help#scoring"},
	{"https://haruspex.test/account?tab=1", "/account?tab=1"},
	{"standings", "/standings"},
	{"https://evil.example/", "/"},
	{"//evil.example/", "/"},
	{`/\evil.example`, "/"},
	{`\/evil.example`, "/"},
	{"/\t/evil.example", "/"},
	{"/\n/evil.example", "/"},
	{"http://haruspex.test/", "/"},
	{"https://haruspex.test:8443/", "/"},
	{"https://haruspex.test.evil.example/", "/"},
	{"https://haruspex.test@evil.example/", "/"},
	{"/.//evil.example", "/"},
	{"https://haruspex.test//evil.example", "/"},
	{`https://haruspex.test/\evil.example`, "/"},
	{"/a/..//evil.example", "/"},
	{"javascript:alert(1)", "/"},
	{"data:text/html,<script>alert(1)</script>", "/"},
	{"", "/"},
	{"https://", "/"},
}

func TestReturnPathThroughTheHandlers(t *testing.T) {
	for _, v := range returnPathVectors {
		t.Run("login stores "+v.in, func(t *testing.T) {
			a := newApp(t)
			rec := a.do("GET", "/oauth/login?returnUrl="+url.QueryEscape(v.in))
			if got := responseCookie(t, rec, "oauth_return_url"); got != v.want {
				t.Fatalf("stored %q, want %q", got, v.want)
			}
		})
		t.Run("callback lands on "+v.in, func(t *testing.T) {
			s := startSignIn(t, newApp(t), subUser, "/")
			rec := s.callback(withCookie("oauth_return_url", v.in))
			if rec.Code != 307 || location(rec) != testBase+v.want {
				t.Fatalf("status %d Location %q, want %q", rec.Code, location(rec), testBase+v.want)
			}
			// Still signed in: a bad return path is not a failed sign-in.
			responseCookie(t, rec, "token")
		})
	}

	// "whatever is returned must resolve to the base origin"
	for _, in := range []string{"//evil.example//", `/\/evil.example`, "///evil.example", `/./\evil.example`,
		"https://haruspex.test//evil.example/path?q=1#h"} {
		t.Run("callback stays on this site for "+in, func(t *testing.T) {
			s := startSignIn(t, newApp(t), subUser, "/")
			loc := location(s.callback(withCookie("oauth_return_url", in)))
			u, err := url.Parse(loc)
			if err != nil || u.Scheme+"://"+u.Host != testBase || strings.HasPrefix(u.Path, "//") {
				t.Fatalf("Location %q leaves the site", loc)
			}
		})
	}

	t.Run("a return path with characters a cookie cannot carry survives the round trip", func(t *testing.T) {
		a := newApp(t)
		in := `/props?q=a b;"c",d&x=é`
		rec := a.do("GET", "/oauth/login?returnUrl="+url.QueryEscape(in))
		stored := responseCookie(t, rec, "oauth_return_url")
		s := startSignIn(t, a, subUser, "/")
		got := location(s.callback(withCookie("oauth_return_url", stored)))
		if got != testBase+stored {
			t.Fatalf("Location %q, want %q", got, testBase+stored)
		}
	})
}

// signIn is a sign-in that has reached identity and come back with a code.
type signIn struct {
	a        *app
	state    string
	verifier string
	returnTo string
	code     string
}

// startSignIn runs /oauth/login and plays identity's part, leaving the test
// holding what the browser would hold when it arrives at the callback.
func startSignIn(t *testing.T, a *app, sub, returnURL string) signIn {
	t.Helper()
	if _, ok := a.idp.profiles[sub]; !ok {
		a.idp.profiles[sub] = profile{Email: "pat.smith@example.com", Username: "patty",
			GivenName: "Pat", FamilyName: "Smith", Picture: "https://img.test/p.png"}
	}
	rec := a.do("GET", "/oauth/login?returnUrl="+url.QueryEscape(returnURL))
	q := queryOf(t, location(rec))
	s := signIn{
		a:        a,
		state:    responseCookie(t, rec, "oauth_state"),
		verifier: responseCookie(t, rec, "oauth_code_verifier"),
		returnTo: responseCookie(t, rec, "oauth_return_url"),
	}
	s.code = a.idp.issueCode(sub, q.Get("code_challenge"), q.Get("redirect_uri"))
	return s
}

// callback calls /oauth/callback as the browser would. Later options
// override the default cookies and query.
func (s signIn) callback(opts ...reqOpt) *httptest.ResponseRecorder {
	return s.callbackQuery("code="+s.code+"&state="+s.state, opts...)
}

func (s signIn) callbackQuery(query string, opts ...reqOpt) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/oauth/callback?"+query, nil)
	cookies := map[string]string{"oauth_state": s.state, "oauth_code_verifier": s.verifier, "oauth_return_url": s.returnTo}
	probe := httptest.NewRequest("GET", "/", nil)
	for _, o := range opts {
		o(probe)
	}
	for _, c := range probe.Cookies() {
		v, _ := url.PathUnescape(c.Value)
		cookies[c.Name] = v
	}
	for _, name := range []string{"oauth_state", "oauth_code_verifier", "oauth_return_url"} {
		if v, ok := cookies[name]; ok && v != dropCookie {
			req.AddCookie(&http.Cookie{Name: name, Value: encodeURIComponent(v)})
		}
	}
	rec := httptest.NewRecorder()
	s.a.handler.ServeHTTP(rec, req)
	return rec
}

// dropCookie, as a cookie's value, leaves that cookie out of the callback.
const dropCookie = "\x00drop"

func without(name string) reqOpt { return withCookie(name, dropCookie) }

// expectRedirectWithoutSession: a 307 to the app's own /login with the given
// error, no session cookies set, and (the pinned quirk) the oauth_* cookies
// NOT cleared.
func expectRedirectWithoutSession(t *testing.T, rec *httptest.ResponseRecorder, path string) {
	t.Helper()
	if rec.Code != 307 || location(rec) != testBase+path {
		t.Fatalf("status %d Location %q, want 307 %q", rec.Code, location(rec), testBase+path)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("cookies were touched on a failed sign-in: %q", got)
	}
}

// Ported from app/oauth/callback/route.test.ts.
func TestOAuthCallbackRejectionsBeforeTokenExchange(t *testing.T) {
	t.Run("redirects IdP errors using error_description", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callbackQuery("error=access_denied&error_description=Nope")
		expectRedirectWithoutSession(t, rec, "/login?error=Nope")
		if len(s.a.idp.requests()) != 0 {
			t.Fatal("the token endpoint was called")
		}
	})

	t.Run("falls back to the error code when there is no description", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		expectRedirectWithoutSession(t, s.callbackQuery("error=access_denied"), "/login?error=access_denied")
	})

	t.Run("an IdP error wins even when a code and state are also present", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callbackQuery("error=server_error&code=" + s.code + "&state=" + s.state)
		expectRedirectWithoutSession(t, rec, "/login?error=server_error")
		if len(s.a.idp.requests()) != 0 {
			t.Fatal("the token endpoint was called")
		}
	})

	t.Run("encodes the IdP's text as encodeURIComponent did", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callbackQuery("error=x&error_description=" + url.QueryEscape(`Code challenge & "method" are required: 100% <b>it's</b> é`))
		want := "/login?error=Code%20challenge%20%26%20%22method%22%20are%20required%3A%20100%25%20%3Cb%3Eit%27s%3C%2Fb%3E%20%C3%A9"
		expectRedirectWithoutSession(t, rec, want)
		// And it cannot break out of the query string or the header.
		rec = s.callbackQuery("error=x&error_description=" + url.QueryEscape("a\r\nSet-Cookie: token=evil&error=b#frag"))
		if strings.ContainsAny(location(rec), "\r\n#") || strings.Count(location(rec), "error=") != 1 {
			t.Fatalf("Location %q", location(rec))
		}
	})

	t.Run("rejects a missing code", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		expectRedirectWithoutSession(t, s.callbackQuery("state="+s.state), "/login?error=Missing+authorization+code")
	})

	t.Run("rejects a missing state", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		expectRedirectWithoutSession(t, s.callbackQuery("code="+s.code), "/login?error=Missing+authorization+code")
	})

	t.Run("rejects a state that differs from the cookie", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callbackQuery("code=" + s.code + "&state=other")
		expectRedirectWithoutSession(t, rec, "/login?error=Invalid+state")
		if len(s.a.idp.requests()) != 0 {
			t.Fatal("the token endpoint was called")
		}
	})

	t.Run("rejects when there is no state cookie", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		expectRedirectWithoutSession(t, s.callback(without("oauth_state")), "/login?error=Invalid+state")
	})

	t.Run("rejects an empty state cookie matched by an empty-looking state", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callbackQuery("code="+s.code+"&state=", withCookie("oauth_state", ""))
		expectRedirectWithoutSession(t, rec, "/login?error=Missing+authorization+code")
	})

	t.Run("the state check does not log the state", func(t *testing.T) {
		logs := captureLogs(t)
		s := startSignIn(t, newApp(t), subUser, "/")
		s.callbackQuery("code=" + s.code + "&state=attacker-chosen-state-value")
		if strings.Contains(logs.String(), "attacker-chosen-state-value") || strings.Contains(logs.String(), s.state) {
			t.Fatalf("log = %s", logs.String())
		}
	})

	t.Run("rejects when there is no verifier cookie", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callback(without("oauth_code_verifier"))
		expectRedirectWithoutSession(t, rec, "/login?error=Missing+code+verifier")
		if len(s.a.idp.requests()) != 0 {
			t.Fatal("the token endpoint was called")
		}
	})

	t.Run("builds redirects from the request origin when APP_BASE_URL is unset", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.AppBaseURL = "" })
		rec := a.do("GET", "http://localhost:3000/oauth/callback?error=x&error_description=Nope")
		if location(rec) != "http://localhost:3000/login?error=Nope" {
			t.Fatalf("Location %q", location(rec))
		}
	})
}

func TestOAuthCallbackSuccess(t *testing.T) {
	t.Run("creates a new user, sets the session cookie, clears oauth cookies and redirects to the return URL", func(t *testing.T) {
		a := newApp(t)
		a.idp.accessTTL = 900
		s := startSignIn(t, a, subUser, "/competitions/3")
		rec := s.callback()
		if rec.Code != 307 || location(rec) != testBase+"/competitions/3" {
			t.Fatalf("status %d Location %q", rec.Code, location(rec))
		}

		// The token exchange: to IDP_BASE_URL, credentials in the body, the
		// fields in the old order.
		reqs := a.idp.requests()
		if len(reqs) != 1 {
			t.Fatalf("token requests = %d", len(reqs))
		}
		wantBody := "grant_type=authorization_code&code=" + s.code +
			"&redirect_uri=https%3A%2F%2Fharuspex.test%2Foauth%2Fcallback&client_id=" + testClientID +
			"&client_secret=" + testClientSecret + "&code_verifier=" + s.verifier
		if reqs[0].Body != wantBody {
			t.Fatalf("token request body = %q\nwant %q", reqs[0].Body, wantBody)
		}
		if reqs[0].Header.Get("Authorization") != "" || reqs[0].Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatalf("token request headers = %v", reqs[0].Header)
		}

		token := responseCookie(t, rec, "token")
		refresh := responseCookie(t, rec, "refresh_token")
		// Userinfo is called with the access token as a bearer.
		if len(a.idp.userinfoAuth) != 1 || a.idp.userinfoAuth[0] != "Bearer "+token {
			t.Fatal("userinfo was not called with the access token")
		}

		created, err := a.users.FindByIDPSubject(t.Context(), subUser)
		if err != nil || created == nil {
			t.Fatalf("user not created: %v", err)
		}
		if created.Email != "pat.smith@example.com" || created.Name != "Pat Smith" || deref(created.Username) != "patty" ||
			deref(created.PictureURL) != "https://img.test/p.png" || created.IsAdmin {
			t.Fatalf("created = %+v", created)
		}

		want := []string{
			cookieLine("token", token, 900, false),
			// "sets refresh_token (30 days) only when the IdP returns one"
			cookieLine("refresh_token", refresh, 2592000, false),
			"oauth_state=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			"oauth_code_verifier=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			"oauth_return_url=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
		}
		if got := rec.Header().Values("Set-Cookie"); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("Set-Cookie = %q\nwant         %q", got, want)
		}
		wantUser(t, a.echo(withCookie("token", token)), created.ID)
	})

	t.Run("marks the session cookie secure in production", func(t *testing.T) {
		s := startSignIn(t, newApp(t, func(c *Config) { c.NodeEnv = "production" }), subUser, "/")
		lines := setCookieHeaders(t, s.callback())
		for _, name := range []string{"token", "refresh_token"} {
			if !strings.HasSuffix(lines[name], "; HttpOnly; Secure; SameSite=Lax") {
				t.Errorf("%s = %q", name, lines[name])
			}
		}
	})

	t.Run("defaults the return URL to / when the cookie is absent", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/competitions/3")
		if got := location(s.callback(without("oauth_return_url"))); got != testBase+"/" {
			t.Fatalf("Location %q", got)
		}
	})

	t.Run("does not set refresh_token when the IdP returns none", func(t *testing.T) {
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		a.idp.tokenOverride = func(w http.ResponseWriter, _ url.Values) {
			_, _ = w.Write([]byte(`{"access_token":"` + a.idp.sessionToken(subUser) + `","token_type":"Bearer","expires_in":3600}`))
		}
		lines := setCookieHeaders(t, s.callback())
		if _, set := lines["refresh_token"]; set || lines["token"] == "" {
			t.Fatalf("cookies = %v", lines)
		}
	})

	t.Run("new-user name fallback", func(t *testing.T) {
		cases := []struct {
			name     string
			profile  profile
			wantName string
		}{
			{"uses the user info name first", profile{Email: "pat.smith@example.com", Username: "patty", GivenName: " Pat ", FamilyName: "Smith"}, "Pat Smith"},
			{"given name only", profile{Email: "pat.smith@example.com", Username: "patty", GivenName: "Pat"}, "Pat"},
			{"family name only", profile{Email: "pat.smith@example.com", Username: "patty", FamilyName: "Smith"}, "Smith"},
			{"falls back to claims.username", profile{Email: "pat.smith@example.com", Username: "patty", GivenName: "  ", FamilyName: ""}, "patty"},
			{"falls back to the email prefix, with username and picture null", profile{Email: "pat.smith@example.com"}, "pat.smith"},
		}
		for _, tc := range cases {
			a := newApp(t)
			a.idp.profiles[subUser] = tc.profile
			s := startSignIn(t, a, subUser, "/")
			if rec := s.callback(); location(rec) != testBase+"/" {
				t.Fatalf("%s: Location %q", tc.name, location(rec))
			}
			u, _ := a.users.FindByIDPSubject(t.Context(), subUser)
			if u == nil || u.Name != tc.wantName {
				t.Fatalf("%s: user = %+v", tc.name, u)
			}
			if tc.profile.Username == "" && (u.Username != nil || u.PictureURL != nil) {
				t.Fatalf("%s: username and picture should be null: %+v", tc.name, u)
			}
		}
	})

	t.Run("syncs an existing user without creating one", func(t *testing.T) {
		a := newApp(t)
		old := "old-username"
		oldPic := "https://img.test/old.png"
		existing := a.users.Add(ops.User{Name: "Old Name", Email: "old@example.com", IDPUserID: strPtr(subUser),
			Username: &old, PictureURL: &oldPic, IsAdmin: true})
		s := startSignIn(t, a, subUser, "/competitions/3")
		rec := s.callback()
		if location(rec) != testBase+"/competitions/3" {
			t.Fatalf("Location %q", location(rec))
		}
		if a.users.Len() != 1 {
			t.Fatal("a second user was created")
		}
		u, _ := a.users.FindByID(t.Context(), existing.ID)
		if u.Email != "pat.smith@example.com" || u.Name != "Pat Smith" || deref(u.Username) != "patty" ||
			deref(u.PictureURL) != "https://img.test/p.png" || !u.IsAdmin {
			t.Fatalf("synced = %+v", u)
		}
		responseCookie(t, rec, "token")
	})

	t.Run("sync leaves the name alone when identity has none, and clears username and picture", func(t *testing.T) {
		a := newApp(t)
		old := "old-username"
		oldPic := "https://img.test/old.png"
		existing := a.users.Add(ops.User{Name: "Chosen Name", Email: "old@example.com", IDPUserID: strPtr(subUser),
			Username: &old, PictureURL: &oldPic})
		a.idp.profiles[subUser] = profile{Email: "new@example.com"}
		startSignIn(t, a, subUser, "/").callback()
		u, _ := a.users.FindByID(t.Context(), existing.ID)
		if u.Name != "Chosen Name" || u.Email != "new@example.com" || u.Username != nil || u.PictureURL != nil {
			t.Fatalf("synced = %+v", u)
		}
	})

	// Quirk 8, kept.
	t.Run("a failed profile sync is ignored and sign-in proceeds", func(t *testing.T) {
		a := newApp(t)
		a.users.Add(ops.User{Name: "N", Email: "e@example.com", IDPUserID: strPtr(subUser)})
		a.users.SyncErr = errors.New("update failed")
		rec := startSignIn(t, a, subUser, "/").callback()
		if location(rec) != testBase+"/" {
			t.Fatalf("Location %q", location(rec))
		}
		responseCookie(t, rec, "token")
	})

	t.Run("a code cannot be redeemed twice", func(t *testing.T) {
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		s.callback()
		expectRedirectWithoutSession(t, s.callback(), "/login?error=Authentication+failed")
	})
}

func strPtr(s string) *string { return &s }

func TestOAuthCallbackFailuresAfterTokenExchange(t *testing.T) {
	// Quirks 7 and 9 (issue #253), pinned.
	t.Run("rejects a deactivated user with no session cookies and keeps oauth cookies", func(t *testing.T) {
		a := newApp(t)
		existing := a.users.Add(ops.User{Name: "Old Name", Email: "old@example.com", IDPUserID: strPtr(subUser)})
		a.users.Update(existing.ID, deactivated)
		rec := startSignIn(t, a, subUser, "/competitions/3").callback()
		// No session cookies, and the redirect returns before the oauth
		// cookies are cleared.
		expectRedirectWithoutSession(t, rec, "/login?error=Account+is+deactivated")
		// Pinned: the handler still syncs a deactivated user's profile
		// before the check.
		u, _ := a.users.FindByID(t.Context(), existing.ID)
		if u.Email != "pat.smith@example.com" || u.Name != "Pat Smith" || deref(u.Username) != "patty" {
			t.Fatalf("the refused sign-in did not sync the profile: %+v", u)
		}
		if !u.Deactivated() {
			t.Fatal("the sync reactivated the user")
		}
	})

	t.Run("rejects when createUserFromIdp fails", func(t *testing.T) {
		a := newApp(t)
		a.users.CreateErr = errors.New("constraint violated")
		rec := startSignIn(t, a, subUser, "/").callback()
		expectRedirectWithoutSession(t, rec, "/login?error=Failed+to+create+user")
	})

	t.Run("a lookup that errors is treated as not found, and the create then fails", func(t *testing.T) {
		a := newApp(t)
		a.users.Add(ops.User{Name: "N", Email: "e@example.com", IDPUserID: strPtr(subUser)})
		s := startSignIn(t, a, subUser, "/")
		a.users.FindErr = errors.New("connection refused")
		// The fake, like the table, refuses a second row for the subject.
		expectRedirectWithoutSession(t, s.callback(), "/login?error=Failed+to+create+user")
	})

	t.Run("a new user with no email claim and nothing else to name them: Authentication failed", func(t *testing.T) {
		a := newApp(t)
		a.idp.profiles[subUser] = profile{}
		expectRedirectWithoutSession(t, startSignIn(t, a, subUser, "/").callback(), "/login?error=Authentication+failed")
		if a.users.Len() != 0 {
			t.Fatal("a user was created")
		}
	})

	t.Run("a new user with a name but no email claim: Failed to create user", func(t *testing.T) {
		a := newApp(t)
		a.idp.profiles[subUser] = profile{Username: "patty"}
		expectRedirectWithoutSession(t, startSignIn(t, a, subUser, "/").callback(), "/login?error=Failed+to+create+user")
		if a.users.Len() != 0 {
			t.Fatal("a user was created")
		}
	})

	t.Run("rejects when exchangeCodeForTokens fails", func(t *testing.T) {
		responses := map[string]func(http.ResponseWriter, url.Values){
			"invalid_grant": func(w http.ResponseWriter, _ url.Values) { oauthError(w, 400, "invalid_grant") },
			"a 500":         func(w http.ResponseWriter, _ url.Values) { w.WriteHeader(500) },
			"not JSON":      func(w http.ResponseWriter, _ url.Values) { _, _ = w.Write([]byte("<html>")) },
		}
		for name, serve := range responses {
			a := newApp(t)
			s := startSignIn(t, a, subUser, "/")
			a.idp.tokenOverride = serve
			rec := s.callback()
			expectRedirectWithoutSession(t, rec, "/login?error=Authentication+failed")
			if len(a.idp.userinfoAuth) != 0 || a.users.Len() != 0 {
				t.Fatalf("%s: the sign-in carried on past the failed exchange", name)
			}
		}
	})

	t.Run("rejects a wrong PKCE verifier (identity refuses the exchange)", func(t *testing.T) {
		s := startSignIn(t, newApp(t), subUser, "/")
		rec := s.callback(withCookie("oauth_code_verifier", strings.Repeat("0", 128)))
		expectRedirectWithoutSession(t, rec, "/login?error=Authentication+failed")
	})

	t.Run("rejects when the returned access token does not validate", func(t *testing.T) {
		for name, mod := range map[string]tokenMod{
			"another app's audience": claim("aud", []string{"ethanswan:sensibility"}),
			"the MCP audience":       claim("aud", []string{testResource}),
			"another issuer":         claim("iss", "https://evil.example"),
			"already expired":        claim("exp", newClock().Now().Unix()-1),
		} {
			a := newApp(t)
			s := startSignIn(t, a, subUser, "/")
			a.idp.accessMods = []tokenMod{mod}
			rec := s.callback()
			expectRedirectWithoutSession(t, rec, "/login?error=Authentication+failed")
			if len(a.idp.userinfoAuth) != 0 || a.users.Len() != 0 {
				t.Fatalf("%s: the sign-in carried on past the bad token", name)
			}
		}
	})

	t.Run("rejects when the response has no access token", func(t *testing.T) {
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		a.idp.tokenOverride = func(w http.ResponseWriter, _ url.Values) { _, _ = w.Write([]byte(`{"expires_in":3600}`)) }
		expectRedirectWithoutSession(t, s.callback(), "/login?error=Authentication+failed")
	})

	t.Run("rejects when userinfo fails", func(t *testing.T) {
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		a.idp.userinfoOverride = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }
		expectRedirectWithoutSession(t, s.callback(), "/login?error=Authentication+failed")
		if a.users.Len() != 0 {
			t.Fatal("a user was created")
		}
	})

	t.Run("identity's keys unreachable during sign-in: Authentication failed", func(t *testing.T) {
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		a.idp.jwksOverride = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }
		expectRedirectWithoutSession(t, s.callback(), "/login?error=Authentication+failed")
	})

	t.Run("failures are logged without the code, the verifier, tokens or the client secret", func(t *testing.T) {
		logs := captureLogs(t)
		a := newApp(t)
		s := startSignIn(t, a, subUser, "/")
		var issued string
		a.idp.tokenOverride = func(w http.ResponseWriter, _ url.Values) {
			issued = a.idp.sessionToken(subUser, claim("aud", "wrong"))
			_, _ = w.Write([]byte(`{"access_token":"` + issued + `","refresh_token":"rt-secret-value-123456","expires_in":3600}`))
		}
		s.callback()
		out := logs.String()
		if !strings.Contains(out, "OAuth callback error") {
			t.Fatalf("log = %s", out)
		}
		for _, secret := range []string{s.code, s.verifier, s.state, "rt-secret-value-123456", testClientSecret} {
			if strings.Contains(out, secret) {
				t.Fatalf("log leaks %q", secret)
			}
		}
		assertNoTokenIn(t, out, issued)
	})
}
