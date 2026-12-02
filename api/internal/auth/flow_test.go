package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The whole life of a session, over real HTTP with a browser-like cookie
// jar: sign in, use the session, have it refreshed, sign out.
func TestFullSessionFlow(t *testing.T) {
	logs := captureLogs(t)

	c := newClock()
	idp := newFakeIDP(t, c)
	idp.profiles[subUser] = profile{Email: "pat.smith@example.com", Username: "patty", GivenName: "Pat", FamilyName: "Smith"}

	var handler http.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(server.Close)

	cfg := baseConfig(idp.srv.URL)
	cfg.AppBaseURL = server.URL
	users := NewMemoryUserStore()
	svc := New(Options{Config: cfg, Users: users, Now: c.Now})
	t.Cleanup(svc.Wait)
	handler = wire(svc, cfg)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	appURL, _ := url.Parse(server.URL)
	cookies := func() map[string]string {
		out := map[string]string{}
		for _, ck := range jar.Cookies(appURL) {
			out[ck.Name], _ = url.PathUnescape(ck.Value)
		}
		return out
	}
	call := func(method, path string, header map[string]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}
	me := func() map[string]any {
		t.Helper()
		resp, body := call("GET", "/api/v1/me", nil)
		if resp.StatusCode != 200 {
			t.Fatalf("/me: %d %s", resp.StatusCode, body)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var secrets []string

	// 1. Signed out.
	if got := me(); got["user"] != nil {
		t.Fatalf("/me before sign-in = %v", got)
	}

	// 2. Start sign-in. The browser is sent to identity's public address.
	resp, _ := call("GET", "/oauth/login?returnUrl="+url.QueryEscape("/competitions/3?tab=props"), nil)
	if resp.StatusCode != 307 || !strings.HasPrefix(resp.Header.Get("Location"), testIssuer+"/oauth/authorize?") {
		t.Fatalf("login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	authorize := queryOf(t, resp.Header.Get("Location"))
	if authorize.Get("redirect_uri") != server.URL+"/oauth/callback" || authorize.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize parameters = %v", authorize)
	}
	held := cookies()
	if held["oauth_state"] != authorize.Get("state") || held["oauth_code_verifier"] == "" || held["oauth_return_url"] != "/competitions/3?tab=props" {
		t.Fatalf("cookies after login = %v", held)
	}
	secrets = append(secrets, held["oauth_state"], held["oauth_code_verifier"])

	// 3. identity signs the reader in and sends them back. It appends iss,
	// which is ignored.
	code := idp.issueCode(subUser, authorize.Get("code_challenge"), authorize.Get("redirect_uri"))
	secrets = append(secrets, code)
	resp, _ = call("GET", "/oauth/callback?code="+code+"&state="+authorize.Get("state")+"&iss="+url.QueryEscape(testIssuer), nil)
	if resp.StatusCode != 307 || resp.Header.Get("Location") != server.URL+"/competitions/3?tab=props" {
		t.Fatalf("callback: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	held = cookies()
	if held["token"] == "" || held["refresh_token"] == "" {
		t.Fatalf("no session cookies after the callback: %v", held)
	}
	for _, name := range []string{"oauth_state", "oauth_code_verifier", "oauth_return_url"} {
		if _, still := held[name]; still {
			t.Fatalf("%s survived a successful sign-in", name)
		}
	}
	firstToken, firstRefresh := held["token"], held["refresh_token"]
	secrets = append(secrets, firstRefresh)

	// 4. The session works, and the first sign-in created the user.
	got := me()
	user, _ := got["user"].(map[string]any)
	if user == nil || user["email"] != "pat.smith@example.com" || user["name"] != "Pat Smith" ||
		user["username"] != "patty" || user["is_admin"] != false || user["idp_user_id"] != subUser {
		t.Fatalf("/me after sign-in = %v", got)
	}
	if users.Len() != 1 {
		t.Fatalf("users = %d", users.Len())
	}

	// 5. Most of an hour passes. The next request refreshes the session and
	// is served with the new token.
	c.Advance(time.Hour - 30*time.Second)
	if got := me(); got["user"] == nil {
		t.Fatalf("/me across the refresh = %v", got)
	}
	held = cookies()
	if held["token"] == firstToken || held["refresh_token"] == firstRefresh || held["token"] == "" {
		t.Fatalf("the session was not refreshed: %v", held)
	}
	if idp.refreshCount() != 1 {
		t.Fatalf("refresh calls = %d", idp.refreshCount())
	}
	secondToken := held["token"]
	secrets = append(secrets, held["refresh_token"])

	// The old token, replayed past its expiry by someone who kept it, is
	// dead; the new one is good for another hour.
	c.Advance(31 * time.Second)
	if got := me(); got["user"] == nil {
		t.Fatalf("/me on the refreshed token = %v", got)
	}
	if idp.refreshCount() != 1 {
		t.Fatalf("refreshed again too early: %d", idp.refreshCount())
	}

	// 6. Sign out: a same-origin JSON POST. The browser also holds an
	// impersonate and a refresh_backoff cookie, so the check below proves
	// all four go, not merely the two this flow happened to set.
	jar.SetCookies(appURL, []*http.Cookie{
		{Name: "impersonate", Value: "held", Path: "/"},
		{Name: "refresh_backoff", Value: "1", Path: "/"},
	})
	held = cookies()
	for _, name := range []string{"token", "refresh_token", "impersonate", "refresh_backoff"} {
		if _, ok := held[name]; !ok {
			t.Fatalf("before sign-out the browser has no %s cookie", name)
		}
	}
	resp, body := call("POST", "/api/v1/logout", map[string]string{"Content-Type": "application/json", "Origin": server.URL})
	if resp.StatusCode != 204 {
		t.Fatalf("logout: %d %s", resp.StatusCode, body)
	}
	held = cookies()
	for _, name := range []string{"token", "refresh_token", "impersonate", "refresh_backoff"} {
		if _, still := held[name]; still {
			t.Fatalf("the %s cookie survived sign-out", name)
		}
	}

	// 7. Signed out, nothing refreshes.
	if got := me(); got["user"] != nil {
		t.Fatalf("/me after sign-out = %v", got)
	}
	if idp.refreshCount() != 1 {
		t.Fatalf("a signed-out request refreshed: %d", idp.refreshCount())
	}

	// 8. A token cookie that cannot be read counts as near expiry, so it is
	// traded for a new one whenever a refresh token is present. Sign-out left
	// none, so a planted one gets nobody back.
	jar.SetCookies(appURL, []*http.Cookie{{Name: "token", Value: "x", Path: "/"}})
	if got := me(); got["user"] != nil {
		t.Fatalf("/me with a planted token after sign-out = %v", got)
	}
	if idp.refreshCount() != 1 {
		t.Fatalf("a planted token after sign-out refreshed: %d", idp.refreshCount())
	}

	// Nothing secret reached the log at any point.
	svc.Wait()
	out := logs.String()
	for _, secret := range append(secrets, testClientSecret, testJWTSecret) {
		if secret != "" && strings.Contains(out, secret) {
			t.Fatalf("the log contains a secret (%d characters long)", len(secret))
		}
	}
	assertNoTokenIn(t, out, firstToken)
	assertNoTokenIn(t, out, secondToken)
	if !strings.Contains(out, "Successful IDP login") {
		t.Fatal("the sign-in was not logged")
	}
}
