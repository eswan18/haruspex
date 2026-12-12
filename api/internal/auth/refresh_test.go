package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// refreshWorld is a signed-in reader whose access token is about to expire.
type refreshWorld struct {
	*app
	userID       int64
	oldToken     string
	refreshToken string
}

// newRefreshWorld mints a token with `left` to live (negative: already
// expired) and a live refresh token.
func newRefreshWorld(t *testing.T, left time.Duration, mods ...func(*Config)) refreshWorld {
	t.Helper()
	a := newApp(t, mods...)
	u := a.addUser(subUser)
	token := a.idp.sessionToken(subUser, claim("exp", a.clock.Now().Add(left).Unix()))
	return refreshWorld{app: a, userID: u.ID, oldToken: token, refreshToken: a.idp.newRefreshToken(subUser)}
}

func (w refreshWorld) request(extra ...reqOpt) *httptest.ResponseRecorder {
	opts := append([]reqOpt{withCookie("token", w.oldToken), withCookie("refresh_token", w.refreshToken)}, extra...)
	return w.do("GET", "/api/v1/echo", opts...)
}

// Ported from lib/auth/token-refresh.test.ts.
func TestTokenNearExpiry(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	payload := func(v any) string {
		return "h." + base64.RawURLEncoding.EncodeToString([]byte(mustJSON(v))) + ".s"
	}
	nowSec := now.Unix()

	t.Run("decodeJwtExp", func(t *testing.T) {
		for name, token := range map[string]string{
			"returns null for an empty string":                        "",
			"returns null for a token missing dot separators":         "nodots",
			"returns null when the payload is not valid base64 JSON":  "h.!!!notbase64!!!.s",
			"returns null when the payload has no exp claim":          payload(map[string]any{"sub": "x"}),
			"returns null when exp is a string (wrong type)":          payload(map[string]any{"exp": "123"}),
			"returns null when exp is null":                           payload(map[string]any{"exp": nil}),
			"returns null when the payload is JSON but not an object": "h." + base64.RawURLEncoding.EncodeToString([]byte(`[1]`)) + ".s",
		} {
			if _, ok := unverifiedExp(token); ok {
				t.Errorf("%s: got an exp", name)
			}
		}
		if exp, ok := unverifiedExp(payload(map[string]any{"exp": 1700000123})); !ok || exp != 1700000123 {
			t.Errorf("returns the exp claim (seconds) from a valid payload: got %v, %v", exp, ok)
		}
		// Node's base64url decoder tolerated padding; so does this.
		padded := "h." + base64.URLEncoding.EncodeToString([]byte(`{"exp":1700000123}`)) + ".s"
		if exp, ok := unverifiedExp(padded); !ok || exp != 1700000123 {
			t.Errorf("padded payload: got %v, %v", exp, ok)
		}
	})

	t.Run("isTokenNearExpiry", func(t *testing.T) {
		cases := []struct {
			name  string
			token string
			want  bool
		}{
			{"returns true when the token is malformed", "garbage", true},
			{"returns true when the token has no exp claim", payload(map[string]any{"sub": "x"}), true},
			{"returns false when exp is comfortably beyond now + buffer", payload(map[string]any{"exp": nowSec + 3600}), false},
			{"returns true when exp is within the buffer window", payload(map[string]any{"exp": nowSec + 30}), true},
			{"returns true when exp is already in the past", payload(map[string]any{"exp": nowSec - 10}), true},
			{"exactly at the buffer is not yet near (strict less-than)", payload(map[string]any{"exp": nowSec + 60}), false},
			{"one second inside the buffer", payload(map[string]any{"exp": nowSec + 59}), true},
		}
		for _, tc := range cases {
			if got := tokenNearExpiry(tc.token, now, 60*time.Second); got != tc.want {
				t.Errorf("%s: got %v", tc.name, got)
			}
		}
	})
}

// Ported from proxy.test.ts, minus the redirects (this layer never answers
// for the endpoint; "signed out" here is an anonymous caller).
func TestRefresh(t *testing.T) {
	t.Run("passes a fresh token through without calling refresh", func(t *testing.T) {
		w := newRefreshWorld(t, time.Hour)
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		if w.idp.refreshCount() != 0 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("refreshes %d, cookies %v", w.idp.refreshCount(), rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("a token 61 s from expiry is not refreshed; 59 s is", func(t *testing.T) {
		w := newRefreshWorld(t, 61*time.Second)
		w.request()
		if w.idp.refreshCount() != 0 {
			t.Fatal("refreshed too early")
		}
		w.clock.Advance(2 * time.Second)
		w.request()
		if w.idp.refreshCount() != 1 {
			t.Fatalf("refreshes = %d, want 1", w.idp.refreshCount())
		}
	})

	t.Run("expired token and no refresh_token cookie: anonymous, nothing touched", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		rec := w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken))
		wantAnonymous(t, decodeBody(t, rec))
		if w.idp.refreshCount() != 0 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("identity was called or cookies changed")
		}
	})

	t.Run("near expiry and no refresh_token cookie: the token still works until it expires", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		rec := w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken))
		wantUser(t, decodeBody(t, rec), w.userID)
	})

	// A refresh here would spend the refresh token for nothing, and a
	// concurrent request sharing its result could set the cookies again
	// after sign-out had cleared them.
	for _, left := range []time.Duration{30 * time.Second, -time.Minute} {
		t.Run(fmt.Sprintf("sign-out does not refresh (token had %v left)", left), func(t *testing.T) {
			w := newRefreshWorld(t, left)
			rec := w.do("POST", "/api/v1/logout", sameOrigin(),
				withCookie("token", w.oldToken), withCookie("refresh_token", w.refreshToken))
			if rec.Code != 204 {
				t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
			}
			if w.idp.refreshCount() != 0 {
				t.Fatalf("sign-out refreshed: %d", w.idp.refreshCount())
			}
			for _, ck := range rec.Result().Cookies() {
				if ck.Value != "" || ck.MaxAge >= 0 {
					t.Fatalf("sign-out set a cookie: %v", rec.Header().Values("Set-Cookie"))
				}
			}
		})
	}

	t.Run("an unreadable token cookie does not make sign-out refresh", func(t *testing.T) {
		w := newRefreshWorld(t, time.Hour)
		w.do("POST", "/api/v1/logout", sameOrigin(),
			withCookie("token", "garbage"), withCookie("refresh_token", w.refreshToken))
		if w.idp.refreshCount() != 0 {
			t.Fatalf("sign-out refreshed: %d", w.idp.refreshCount())
		}
	})

	t.Run("a refresh_token cookie recovers a returning browser after its token cookie expired", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		rec := w.do("GET", "/api/v1/echo", withCookie("refresh_token", w.refreshToken))
		wantUser(t, decodeBody(t, rec), w.userID)
		if w.idp.refreshCount() != 1 {
			t.Fatal("expected one renewal")
		}
	})

	for _, left := range []time.Duration{30 * time.Second, -time.Minute} {
		t.Run(fmt.Sprintf("sets a new token cookie when refresh succeeds (token had %v left)", left), func(t *testing.T) {
			w := newRefreshWorld(t, left)
			rec := w.request()
			// "forwards the new token to downstream handlers on the same
			// request": the caller is resolved from the NEW token.
			wantUser(t, decodeBody(t, rec), w.userID)

			cookies := rec.Result().Cookies()
			if len(cookies) != 2 || cookies[0].Name != "token" || cookies[1].Name != "refresh_token" {
				t.Fatalf("cookies = %v", rec.Header().Values("Set-Cookie"))
			}
			newToken, newRefresh := cookieValueOf(t, cookies[0]), cookieValueOf(t, cookies[1])
			if newToken == w.oldToken || newRefresh == w.refreshToken {
				t.Fatal("the cookies were not replaced")
			}
			lines := setCookieHeaders(t, rec)
			if want := cookieLine("token", newToken, refreshTokenMaxAge, false); lines["token"] != want {
				t.Fatalf("token cookie = %q\nwant           %q", lines["token"], want)
			}
			// "updates both cookies when refresh response rotates the
			// refresh_token": 30 days.
			if want := cookieLine("refresh_token", newRefresh, 2592000, false); lines["refresh_token"] != want {
				t.Fatalf("refresh cookie = %q\nwant             %q", lines["refresh_token"], want)
			}
			if _, err := w.svc.validator.ValidateSession(context.Background(), newToken); err != nil {
				t.Fatalf("the new token does not validate: %v", err)
			}
		})
	}

	t.Run("cookies are Secure in production", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second, func(c *Config) { c.NodeEnv = "production" })
		for name, line := range setCookieHeaders(t, w.request()) {
			if !strings.HasSuffix(line, "; HttpOnly; Secure; SameSite=Lax") {
				t.Errorf("%s = %q", name, line)
			}
		}
	})

	t.Run("leaves refresh_token alone when identity does not rotate it", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		w.idp.rotateRefresh = false
		w.idp.accessTTL = 900
		rec := w.request()
		lines := setCookieHeaders(t, rec)
		if len(lines) != 1 || !strings.Contains(lines["token"], "; Max-Age=2592000;") {
			t.Fatalf("cookies = %v", lines)
		}
	})

	t.Run("the refresh request is the old client's, byte for byte", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		w.request()
		reqs := w.idp.requests()
		if len(reqs) != 1 {
			t.Fatalf("token requests = %d", len(reqs))
		}
		want := "grant_type=refresh_token&refresh_token=" + formEncode(w.refreshToken) +
			"&client_id=" + testClientID + "&client_secret=" + testClientSecret
		if reqs[0].Body != want {
			t.Fatalf("body = %q\nwant   %q", reqs[0].Body, want)
		}
		if got := reqs[0].Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Fatalf("Content-Type = %q", got)
		}
		if reqs[0].Header.Get("Authorization") != "" {
			t.Fatal("client authentication must be in the body (client_secret_post)")
		}
	})

	// Ported as a quirk ("is refreshed"), changed on purpose (DECISIONS.md,
	// 81): a refresh needs a token identity signed, so that a made-up pair of
	// cookies cannot make the server write to the database and call identity.
	t.Run("a token that is not a JWT at all, with a refresh token, is not refreshed", func(t *testing.T) {
		w := newRefreshWorld(t, time.Hour)
		rec := w.do("GET", "/api/v1/echo", withCookie("token", "garbage"), withCookie("refresh_token", w.refreshToken))
		wantAnonymous(t, decodeBody(t, rec))
		if w.idp.refreshCount() != 0 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("refreshes = %d, cookies %v", w.idp.refreshCount(), rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("clears the session when the IdP rejects the grant", func(t *testing.T) {
		for _, left := range []time.Duration{30 * time.Second, -time.Minute} {
			w := newRefreshWorld(t, left)
			rec := w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken), withCookie("refresh_token", "revoked-token"))
			wantAnonymous(t, decodeBody(t, rec))
			got := rec.Header().Values("Set-Cookie")
			want := []string{
				"token=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
				"refresh_token=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
				"refresh_backoff=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("Set-Cookie = %q\nwant %q", got, want)
			}
		}
	})
}

// The classification table of platform.md section 2.5, each row a response
// identity's token endpoint can really give (lib/idp/client.test.ts:133-200).
func TestRefreshClassification(t *testing.T) {
	respond := func(status int, body string) func(http.ResponseWriter, url.Values) {
		return func(w http.ResponseWriter, _ url.Values) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	oauth := func(code string) string { return `{"error":"` + code + `","error_description":"x"}` }

	ends := []struct {
		name   string
		status int
		body   string
	}{
		{"token row missing or already revoked", 400, oauth("invalid_grant")},
		{"refresh token older than 30 days", 400, oauth("invalid_grant")},
		{"token issued to a different client", 400, oauth("invalid_grant")},
		{"user deactivated in the IdP", 400, oauth("invalid_grant")},
		{"legacy token carrying admin scopes", 400, oauth("invalid_scope")},
		{"refresh_token field missing", 400, oauth("invalid_request")},
		{"an error code with no description", 400, `{"error":"invalid_grant"}`},
	}
	for _, tc := range ends {
		t.Run("ends the session for "+tc.name, func(t *testing.T) {
			for _, left := range []time.Duration{30 * time.Second, -time.Minute} {
				w := newRefreshWorld(t, left)
				w.idp.tokenOverride = respond(tc.status, tc.body)
				rec := w.request()
				wantAnonymous(t, decodeBody(t, rec))
				lines := setCookieHeaders(t, rec)
				for _, name := range []string{"token", "refresh_token", "refresh_backoff"} {
					if lines[name] != cookieLine(name, "", 0, false) {
						t.Fatalf("%s not cleared: %v", name, lines)
					}
				}
			}
		})
	}

	keeps := []struct {
		name  string
		serve func(http.ResponseWriter, url.Values)
	}{
		{"an unknown client error", respond(400, oauth("unauthorized_client"))},
		{"an unknown code", respond(403, oauth("something_new"))},
		{"an empty code", respond(400, oauth(""))},
		{"a gateway returning a grant code", respond(502, oauth("invalid_grant"))},
		{"a DB error inside the IdP", respond(400, oauth("server_error"))},
		{"server_error with a 500", respond(500, oauth("server_error"))},
		{"temporarily_unavailable", respond(503, oauth("temporarily_unavailable"))},
		{"our own client credentials being wrong", respond(401, oauth("invalid_client"))},
		{"the rate limiter (plain text, not JSON)", respond(429, "Rate limit exceeded. Please try again later.")},
		{"a chi Recoverer panic with an empty body", respond(500, "")},
		{"a gateway HTML error page", respond(502, "<html>502 Bad Gateway</html>")},
		{"a chi Timeout with an empty body", respond(504, "")},
		{"null as a body", respond(400, "null")},
		{"a bare JSON string as a body", respond(400, `"invalid_grant"`)},
		{"an array as a body", respond(400, "[]")},
		{"a number as a body", respond(400, "7")},
		{"an error member that is not a string", respond(400, `{"error":{"code":"invalid_grant"}}`)},
		{"a 200 that is not JSON", respond(200, "<html>ok</html>")},
		{"a 200 with no access_token (malformed response)", respond(200, `{"expires_in":3600}`)},
		{"a 200 with no expires_in (malformed response)", respond(200, `{"access_token":"abc"}`)},
		{"a 200 with expires_in 0", respond(200, `{"access_token":"abc","expires_in":0}`)},
		{"a 200 carrying an OAuth error", respond(200, oauth("invalid_grant"))},
		{"a timeout", func(w http.ResponseWriter, _ url.Values) { time.Sleep(300 * time.Millisecond) }},
	}
	for _, tc := range keeps {
		t.Run("keeps the session for "+tc.name, func(t *testing.T) {
			// "keeps a still-valid session and lets the request through".
			w := newRefreshWorld(t, 30*time.Second)
			w.svc.idp.refreshWait = 100 * time.Millisecond
			w.idp.tokenOverride = tc.serve
			rec := w.request()
			wantUser(t, decodeBody(t, rec), w.userID)
			wantOnlyBackoff(t, rec)

			// "keeps the cookies even when the access token has actually
			// expired": the reader is signed out for now, the session is not.
			w = newRefreshWorld(t, -time.Minute)
			w.svc.idp.refreshWait = 100 * time.Millisecond
			w.idp.tokenOverride = tc.serve
			rec = w.request()
			if rec.Code != 503 {
				t.Fatalf("expired during outage: %d", rec.Code)
			}
			wantOnlyBackoff(t, rec)
		})
	}

	t.Run("keeps the session when identity cannot be reached at all", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		// Keys first, while identity is up: this test is about the refresh.
		if _, err := w.svc.validator.ValidateSession(context.Background(), w.oldToken); err != nil {
			t.Fatal(err)
		}
		w.idp.srv.Close()
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		wantOnlyBackoff(t, rec)
	})

	t.Run("the failure is logged without tokens or the client secret", func(t *testing.T) {
		logs := captureLogs(t)
		w := newRefreshWorld(t, 30*time.Second)
		w.idp.tokenOverride = respond(502, "<html>upstream said: "+w.refreshToken+"</html>")
		w.request()
		out := logs.String()
		if !strings.Contains(out, "Token refresh failed; keeping the session") {
			t.Fatalf("log = %s", out)
		}
		for _, secret := range []string{w.refreshToken, formEncode(w.refreshToken), testClientSecret} {
			if strings.Contains(out, secret) {
				t.Fatalf("log leaks %q: %s", secret, out)
			}
		}
		assertNoTokenIn(t, out, w.oldToken)
	})
}

func wantOnlyBackoff(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	got := rec.Header().Values("Set-Cookie")
	if len(got) != 1 || got[0] != "refresh_backoff=1; Path=/; Max-Age=30; HttpOnly; SameSite=Lax" {
		t.Fatalf("Set-Cookie = %q, want only the 30 s backoff", got)
	}
}

func TestRefreshBackoff(t *testing.T) {
	t.Run("does not call the IdP again while the backoff cookie is set", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		rec := w.request(withCookie("refresh_backoff", "1"))
		wantUser(t, decodeBody(t, rec), w.userID)
		if w.idp.refreshCount() != 0 {
			t.Fatal("identity was called during the backoff")
		}
		// "does not extend its own backoff while skipping"
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("cookies changed: %v", rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("during backoff an expired token gets a service error, cookies untouched", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		rec := w.request(withCookie("refresh_backoff", "1"))
		if rec.Code != 503 {
			t.Fatalf("status %d", rec.Code)
		}
		if w.idp.refreshCount() != 0 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("identity was called or cookies changed")
		}
	})

	t.Run("an empty backoff cookie still counts", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		w.request(withCookie("refresh_backoff", ""))
		if w.idp.refreshCount() != 0 {
			t.Fatal("identity was called")
		}
	})

	t.Run("the process remembers a failure for 30 s even from a browser that lost the cookie", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		w.idp.tokenOverride = func(rw http.ResponseWriter, _ url.Values) { rw.WriteHeader(502) }
		w.request()
		w.request()
		if got := w.idp.refreshCount(); got != 1 {
			t.Fatalf("refresh calls = %d, want 1", got)
		}
		// The session recovers by itself once the backoff has passed and
		// identity is well again.
		w.idp.mu.Lock()
		w.idp.tokenOverride = nil
		w.idp.mu.Unlock()
		w.clock.Advance(refreshFailureMemory)
		rec := w.request()
		if got := w.idp.refreshCount(); got != 2 {
			t.Fatalf("refresh calls = %d, want 2", got)
		}
		if len(rec.Result().Cookies()) != 2 {
			t.Fatalf("cookies = %v", rec.Header().Values("Set-Cookie"))
		}
	})
}

// The point of the exercise: identity's refresh tokens are single-use and
// reuse revokes the whole sign-in (trap T2, quirk 2).
func TestConcurrentRefreshesAreCollapsed(t *testing.T) {
	const n = 50
	w := newRefreshWorld(t, 30*time.Second)
	w.idp.refreshDelay = 150 * time.Millisecond // hold the door so they all pile up

	type result struct {
		status              int
		userID              any
		token, refreshToken string
	}
	results := make([]result, n)
	var start, done sync.WaitGroup
	start.Add(1)
	for i := 0; i < n; i++ {
		done.Add(1)
		go func(i int) {
			defer done.Done()
			start.Wait()
			rec := w.request()
			res := result{status: rec.Code}
			var body map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			res.userID = body["user_id"]
			for _, c := range rec.Result().Cookies() {
				switch c.Name {
				case "token":
					res.token, _ = url.PathUnescape(c.Value)
				case "refresh_token":
					res.refreshToken, _ = url.PathUnescape(c.Value)
				}
			}
			results[i] = res
		}(i)
	}
	start.Done()
	done.Wait()

	if got := w.idp.refreshCount(); got != 1 {
		t.Fatalf("identity saw %d refresh calls for one refresh token, want exactly 1", got)
	}
	w.idp.mu.Lock()
	reuse := w.idp.reuseDetected
	w.idp.mu.Unlock()
	if reuse {
		t.Fatal("identity detected refresh-token reuse (it would have revoked the sign-in)")
	}
	first := results[0]
	if first.token == "" || first.refreshToken == "" || first.token == w.oldToken {
		t.Fatalf("no new cookies: %+v", first)
	}
	for i, r := range results {
		if r.status != 200 || r.userID != float64(w.userID) {
			t.Fatalf("request %d: status %d user %v", i, r.status, r.userID)
		}
		if r.token != first.token || r.refreshToken != first.refreshToken {
			t.Fatalf("request %d got different cookies from request 0", i)
		}
	}

	t.Run("a straggler still carrying the spent refresh token gets the same cookies, not a second refresh", func(t *testing.T) {
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		cookies := rec.Result().Cookies()
		if len(cookies) != 2 || cookieValueOf(t, cookies[0]) != first.token || cookieValueOf(t, cookies[1]) != first.refreshToken {
			t.Fatalf("cookies = %v", rec.Header().Values("Set-Cookie"))
		}
		if got := w.idp.refreshCount(); got != 1 {
			t.Fatalf("refresh calls = %d, want 1", got)
		}
	})

	t.Run("the memory is short: after a minute the old refresh token is tried again", func(t *testing.T) {
		w.clock.Advance(refreshMemory)
		rec := w.request()
		// identity now refuses it as spent, which ends that session.
		wantAnonymous(t, decodeBody(t, rec))
		if got := w.idp.refreshCount(); got != 2 {
			t.Fatalf("refresh calls = %d, want 2", got)
		}
	})

	t.Run("different refresh tokens are not collapsed together", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		a.addUser(subOther)
		a.idp.refreshDelay = 50 * time.Millisecond
		var wg sync.WaitGroup
		for _, sub := range []string{subUser, subOther} {
			wg.Add(1)
			go func(sub string) {
				defer wg.Done()
				a.do("GET", "/api/v1/echo",
					withCookie("token", a.idp.sessionToken(sub, claim("exp", a.clock.Now().Unix()+10))),
					withCookie("refresh_token", a.idp.newRefreshToken(sub)))
			}(sub)
		}
		wg.Wait()
		if got := a.idp.refreshCount(); got != 2 {
			t.Fatalf("refresh calls = %d, want 2", got)
		}
	})
}

func TestRefresherDirectly(t *testing.T) {
	t.Run("a waiter whose request is cancelled gets no result and does not cancel the call", func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		r := newRefresher(func(ctx context.Context, _ string) (tokenResponse, error) {
			calls.Add(1)
			select {
			case <-release:
				return tokenResponse{AccessToken: "new", ExpiresIn: 60}, nil
			case <-ctx.Done():
				return tokenResponse{}, ctx.Err()
			}
		}, time.Now)

		impatient, cancel := context.WithCancel(context.Background())
		gone := make(chan bool, 1)
		go func() { _, ok := r.refresh(impatient, "rt"); gone <- ok }()
		patient := make(chan refreshResult, 1)
		go func() { res, _ := r.refresh(context.Background(), "rt"); patient <- res }()
		time.Sleep(30 * time.Millisecond)
		cancel()
		if ok := <-gone; ok {
			t.Fatal("the cancelled waiter got a result")
		}
		close(release)
		if res := <-patient; res.outcome != refreshSucceeded || res.tokens.AccessToken != "new" {
			t.Fatalf("patient waiter got %+v", res)
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d", calls.Load())
		}
	})

	t.Run("a panic in the call is a failure for every waiter, not a crash or a hang", func(t *testing.T) {
		r := newRefresher(func(context.Context, string) (tokenResponse, error) { panic("boom") }, time.Now)
		res, ok := r.refresh(context.Background(), "rt")
		if !ok || res.outcome != refreshFailed {
			t.Fatalf("result = %+v, %v", res, ok)
		}
	})

	t.Run("a remembered result is not shared with a request presenting a different access token", func(t *testing.T) {
		var calls atomic.Int32
		r := newRefresher(func(context.Context, string) (tokenResponse, error) {
			calls.Add(1)
			return tokenResponse{}, nil
		}, time.Now)
		// One browser's burst: same refresh token, same expiring cookie.
		r.refreshFor(context.Background(), "rt", "access-a")
		r.refreshFor(context.Background(), "rt", "access-a")
		if calls.Load() != 1 {
			t.Fatalf("same pair: calls = %d, want 1", calls.Load())
		}
		// Someone with the refresh token but not that cookie starts their own
		// call, which identity then judges; they get nothing from the memory.
		r.refreshFor(context.Background(), "rt", "access-b")
		r.refreshFor(context.Background(), "rt", "")
		if calls.Load() != 3 {
			t.Fatalf("different access tokens: calls = %d, want 3", calls.Load())
		}
		// And a pair is not confused with another whose parts join the same way.
		r.refreshFor(context.Background(), "r", "taccess-a")
		if calls.Load() != 4 {
			t.Fatalf("boundary: calls = %d, want 4", calls.Load())
		}
	})

	t.Run("classifies the three outcomes", func(t *testing.T) {
		for want, err := range map[refreshOutcome]error{
			refreshSucceeded: nil,
			refreshRejected:  fmt.Errorf("%w: invalid_grant", errRefreshRejected),
			refreshFailed:    errors.New("502"),
		} {
			r := newRefresher(func(context.Context, string) (tokenResponse, error) { return tokenResponse{}, err }, time.Now)
			if res, _ := r.refresh(context.Background(), "rt"); res.outcome != want {
				t.Errorf("err %v: outcome %v, want %v", err, res.outcome, want)
			}
		}
	})

	t.Run("forgets finished refreshes, so the map does not grow without bound", func(t *testing.T) {
		c := newClock()
		r := newRefresher(func(context.Context, string) (tokenResponse, error) {
			return tokenResponse{AccessToken: "a", ExpiresIn: 1}, nil
		}, c.Now)
		for i := 0; i < 100; i++ {
			r.refresh(context.Background(), fmt.Sprintf("rt-%d", i))
		}
		c.Advance(refreshMemory)
		r.refresh(context.Background(), "one-more")
		r.mu.Lock()
		size := len(r.flights)
		r.mu.Unlock()
		if size != 1 {
			t.Fatalf("flights remembered = %d, want 1", size)
		}
	})
}

func TestDeferredRotationAndPinnedIdentity(t *testing.T) {
	w := newRefreshWorld(t, -time.Minute)
	opts := []reqOpt{sameOrigin(), withCookie("token", w.oldToken), withCookie("refresh_token", w.refreshToken), withHeader("Haruspex-Session", "defer-renewal")}
	challenge := w.do("POST", "/api/v1/impersonation", opts...)
	if challenge.Code != 428 || challenge.Header().Get("Haruspex-Session") != "renew" || w.idp.refreshCount() != 0 {
		t.Fatalf("challenge %d, calls %d", challenge.Code, w.idp.refreshCount())
	}
	renewed := w.do("POST", "/api/v1/session/renew", opts...)
	if renewed.Code != 204 || w.idp.refreshCount() != 1 {
		t.Fatalf("renewal %d", renewed.Code)
	}
	token := responseCookie(t, renewed, "token")
	stale := w.do("POST", "/api/v1/logout", sameOrigin(), withCookie("token", token), withHeader("Haruspex-Account", "another-account"))
	if stale.Code != 409 || stale.Header().Get("Haruspex-Session") != "changed" || len(stale.Result().Cookies()) != 0 {
		t.Fatalf("stale logout %d, cookies %d", stale.Code, len(stale.Result().Cookies()))
	}
}
