package auth

import (
	"context"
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

// DECISIONS.md, 81: a renewal costs a database write and a call to identity,
// so a request must show a token identity signed before it may start one, and
// the process puts a ceiling on how many it starts.

// flightCount is how many exchanges this process remembers or has running.
func flightCount(s *Service) int {
	s.refresher.mu.Lock()
	defer s.refresher.mu.Unlock()
	return len(s.refresher.flights)
}

func wantNothingSpent(t *testing.T, a *app, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	wantAnonymous(t, decodeBody(t, rec))
	if n := a.idp.refreshCount(); n != 0 {
		t.Fatalf("identity saw %d refresh calls", n)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("cookies changed: %v", got)
	}
	if n := flightCount(a.svc); n != 0 {
		t.Fatalf("%d exchanges started", n)
	}
}

func TestRenewalNeedsASignedToken(t *testing.T) {
	month := time.Duration(refreshTokenMaxAge) * time.Second
	forged := map[string]func(t *testing.T, w refreshWorld) string{
		"not a JWT": func(*testing.T, refreshWorld) string { return "garbage" },
		"three dots of nothing": func(*testing.T, refreshWorld) string {
			return "a.b.c"
		},
		"unsigned (alg none)": func(t *testing.T, w refreshWorld) string {
			h, c := w.idp.sessionParts(subUser, header("alg", "none"), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
			return b64JSON(t, h) + "." + b64JSON(t, c) + "."
		},
		"HS256 keyed with a guessable secret": func(t *testing.T, w refreshWorld) string {
			h, c := w.idp.sessionParts(subUser, header("alg", "HS256"), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
			return signHS256(t, []byte("secret"), h, c)
		},
		"signed by another key under identity's key id": func(t *testing.T, w refreshWorld) string {
			h, c := w.idp.sessionParts(subUser, claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
			return signES256(t, newKey(t), h, c)
		},
		"signed by another key under an unknown key id": func(t *testing.T, w refreshWorld) string {
			h, c := w.idp.sessionParts(subUser, header("kid", "made-up"), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
			return signES256(t, newKey(t), h, c)
		},
		"identity's token for another app": func(t *testing.T, w refreshWorld) string {
			return w.idp.sessionToken(subUser, claim("aud", []string{"ethanswan:sensibility"}), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
		},
		"identity's MCP token for this app": func(t *testing.T, w refreshWorld) string {
			return w.idp.bearerToken(subUser, "haruspex:read", claim("aud", []string{testAudience, testResource}), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
		},
		"a token naming another issuer": func(t *testing.T, w refreshWorld) string {
			return w.idp.sessionToken(subUser, claim("iss", "https://evil.test"), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
		},
		"a token with no subject": func(t *testing.T, w refreshWorld) string {
			return w.idp.sessionToken(subUser, noClaim("sub"), claim("exp", w.clock.Now().Add(-time.Minute).Unix()))
		},
		"a token with no expiry": func(t *testing.T, w refreshWorld) string {
			return w.idp.sessionToken(subUser, noClaim("exp"))
		},
		"a token that expired longer ago than a session lasts": func(t *testing.T, w refreshWorld) string {
			return w.idp.sessionToken(subUser, claim("exp", w.clock.Now().Add(-month-time.Minute).Unix()))
		},
	}
	for name, mint := range forged {
		for _, grant := range []string{"live", "garbage"} {
			t.Run(name+", with a "+grant+" refresh token", func(t *testing.T) {
				w := newRefreshWorld(t, -time.Minute)
				refresh := w.refreshToken
				if grant == "garbage" {
					refresh = "made-up-refresh-token"
				}
				token := mint(t, w)
				wantNothingSpent(t, w.app, w.do("GET", "/api/v1/echo", withCookie("token", token), withCookie("refresh_token", refresh)))
				// The web client is not asked to renew either: a 428 would only
				// send it to /session/renew for nothing.
				rec := w.do("GET", "/api/v1/echo", withCookie("token", token), withCookie("refresh_token", refresh),
					withHeader("Haruspex-Session", "defer-renewal"))
				wantNothingSpent(t, w.app, rec)
				rec = w.do("POST", "/api/v1/session/renew", sameOrigin(), withCookie("token", token), withCookie("refresh_token", refresh))
				if rec.Code != 204 || w.idp.refreshCount() != 0 || len(rec.Header().Values("Set-Cookie")) != 0 {
					t.Fatalf("renew: status %d, calls %d, cookies %v", rec.Code, w.idp.refreshCount(), rec.Header().Values("Set-Cookie"))
				}
			})
		}
	}

	t.Run("no token cookie at all, once lone refresh tokens are no longer accepted", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		w.svc.refresher.loneUntil = w.clock.Now()
		for _, refresh := range []string{w.refreshToken, "made-up-refresh-token"} {
			wantNothingSpent(t, w.app, w.do("GET", "/api/v1/echo", withCookie("refresh_token", refresh)))
			wantNothingSpent(t, w.app, w.do("GET", "/api/v1/echo", withCookie("refresh_token", refresh),
				withHeader("Haruspex-Session", "defer-renewal")))
		}
	})

	t.Run("a forged token does not refresh even a live refresh token on sign-in's behalf", func(t *testing.T) {
		// The holder of a stolen refresh token alone cannot spend it here.
		w := newRefreshWorld(t, -time.Minute)
		w.svc.refresher.loneUntil = w.clock.Now()
		w.do("GET", "/api/v1/echo", withCookie("token", forged["signed by another key under identity's key id"](t, w)),
			withCookie("refresh_token", w.refreshToken))
		w.idp.mu.Lock()
		spent := w.idp.refreshTokens[w.refreshToken].spent
		w.idp.mu.Unlock()
		if spent {
			t.Fatal("the refresh token was spent")
		}
	})
}

func TestRenewalWithASignedToken(t *testing.T) {
	t.Run("a token that expired a month ago, less a minute, still renews", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Duration(refreshTokenMaxAge)*time.Second+time.Minute)
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		if w.idp.refreshCount() != 1 || len(rec.Result().Cookies()) != 2 {
			t.Fatalf("calls %d, cookies %v", w.idp.refreshCount(), rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("the web client's 428 and renewal work on an expired token", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Hour)
		challenge := w.request(withHeader("Haruspex-Session", "defer-renewal"))
		if challenge.Code != 428 || w.idp.refreshCount() != 0 {
			t.Fatalf("challenge %d, calls %d", challenge.Code, w.idp.refreshCount())
		}
		renewed := w.do("POST", "/api/v1/session/renew", sameOrigin(),
			withCookie("token", w.oldToken), withCookie("refresh_token", w.refreshToken), withHeader("Haruspex-Session", "defer-renewal"))
		if renewed.Code != 204 || w.idp.refreshCount() != 1 || len(renewed.Result().Cookies()) != 2 {
			t.Fatalf("renewal %d, calls %d", renewed.Code, w.idp.refreshCount())
		}
	})

	t.Run("while identity's keys are unreachable the renewal is still tried, as before", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		w.idp.mu.Lock()
		w.idp.jwksOverride = func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) }
		w.idp.mu.Unlock()
		rec := w.request()
		if w.idp.refreshCount() != 1 {
			t.Fatalf("refresh calls = %d, want 1", w.idp.refreshCount())
		}
		// The new token cannot be checked either: retry, never signed out.
		if rec.Code != 503 {
			t.Fatalf("status %d", rec.Code)
		}
	})
}

func TestRenewalLimits(t *testing.T) {
	t.Run("a rejected refresh token, repeated, costs one exchange", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		for range 20 {
			rec := w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken), withCookie("refresh_token", "made-up"))
			wantAnonymous(t, decodeBody(t, rec))
			if lines := setCookieHeaders(t, rec); lines["refresh_token"] != cookieLine("refresh_token", "", 0, false) {
				t.Fatalf("the refresh cookie was not cleared: %v", lines)
			}
		}
		if n := w.idp.refreshCount(); n != 1 {
			t.Fatalf("refresh calls = %d, want 1", n)
		}
		// Whatever access token comes with it: the grant is dead.
		w.addUser(subOther)
		w.do("GET", "/api/v1/echo",
			withCookie("token", w.idp.sessionToken(subOther, claim("exp", w.clock.Now().Add(-time.Minute).Unix()))),
			withCookie("refresh_token", "made-up"))
		w.do("GET", "/api/v1/echo", withCookie("refresh_token", "made-up"))
		if n := w.idp.refreshCount(); n != 1 {
			t.Fatalf("refresh calls = %d, want 1", n)
		}
		w.clock.Advance(rejectedGrantMemory)
		w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken), withCookie("refresh_token", "made-up"))
		if n := w.idp.refreshCount(); n != 2 {
			t.Fatalf("after the memory: refresh calls = %d, want 2", n)
		}
	})

	t.Run("one signed token buys a few exchanges, not one per made-up refresh token", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		for i := range 3 * maxGrantsPerSubject {
			rec := w.do("GET", "/api/v1/echo", withCookie("token", w.oldToken), withCookie("refresh_token", fmt.Sprintf("made-up-%d", i)))
			if i < maxGrantsPerSubject {
				wantAnonymous(t, decodeBody(t, rec))
				continue
			}
			// Refused: an expired session told to retry, backing off.
			wantError(t, rec, 503, "UNKNOWN_ERROR", "Sign-in is temporarily unavailable. Try again shortly.")
			if rec.Header().Get("Retry-After") != "30" {
				t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
			}
			wantOnlyBackoff(t, rec)
		}
		if n := w.idp.refreshCount(); n != maxGrantsPerSubject {
			t.Fatalf("refresh calls = %d, want %d", n, maxGrantsPerSubject)
		}
		// The reader's own refresh token is turned away too while the window
		// lasts (whoever holds their token can do this; see DECISIONS.md 81)...
		w.request()
		if n := w.idp.refreshCount(); n != maxGrantsPerSubject {
			t.Fatalf("refresh calls = %d", n)
		}
		// ...and renews once it has passed.
		w.clock.Advance(subjectWindow)
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		if n := w.idp.refreshCount(); n != maxGrantsPerSubject+1 {
			t.Fatalf("refresh calls = %d", n)
		}
	})

	t.Run("a still-valid token keeps working when its renewal is refused", func(t *testing.T) {
		w := newRefreshWorld(t, 30*time.Second)
		w.svc.refresher.maxFlights = 0
		rec := w.request()
		wantUser(t, decodeBody(t, rec), w.userID)
		wantOnlyBackoff(t, rec)
		if w.idp.refreshCount() != 0 {
			t.Fatal("identity was called")
		}
	})

	t.Run("retrying the same refresh token after a failure costs no more of the budget", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		w.idp.mu.Lock()
		w.idp.tokenOverride = func(rw http.ResponseWriter, _ url.Values) { rw.WriteHeader(502) }
		w.idp.mu.Unlock()
		for range 3 * maxGrantsPerSubject {
			w.request()
			w.clock.Advance(refreshFailureMemory)
		}
		if n := w.idp.refreshCount(); n != 3*maxGrantsPerSubject {
			t.Fatalf("refresh calls = %d", n)
		}
	})

	t.Run("refresh tokens alone draw on one small allowance", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		for i := range unverifiedBurst + 5 {
			rec := w.do("GET", "/api/v1/echo", withCookie("refresh_token", fmt.Sprintf("made-up-%d", i)))
			if i >= unverifiedBurst {
				wantError(t, rec, 503, "UNKNOWN_ERROR", "Sign-in is temporarily unavailable. Try again shortly.")
				wantOnlyBackoff(t, rec)
			}
		}
		if n := w.idp.refreshCount(); n != unverifiedBurst {
			t.Fatalf("refresh calls = %d, want %d", n, unverifiedBurst)
		}
		w.clock.Advance(2 * unverifiedEvery)
		for i := range 5 {
			w.do("GET", "/api/v1/echo", withCookie("refresh_token", fmt.Sprintf("later-%d", i)))
		}
		if n := w.idp.refreshCount(); n != unverifiedBurst+2 {
			t.Fatalf("refresh calls = %d, want %d", n, unverifiedBurst+2)
		}
		// A real reader's lone refresh token still renews when there is room.
		w.clock.Advance(unverifiedEvery)
		rec := w.do("GET", "/api/v1/echo", withCookie("refresh_token", w.refreshToken))
		wantUser(t, decodeBody(t, rec), w.userID)
	})

	t.Run("the ceiling on exchanges in flight holds under a burst of distinct sessions", func(t *testing.T) {
		const sessions, ceiling = 12, 3
		a := newApp(t)
		a.svc.refresher.maxFlights = ceiling
		a.idp.refreshDelay = 300 * time.Millisecond
		type session struct{ token, refresh string }
		all := make([]session, sessions)
		for i := range all {
			sub := fmt.Sprintf("dddddddd-dddd-4ddd-8ddd-%012d", i)
			a.addUser(sub)
			all[i] = session{
				token:   a.idp.sessionToken(sub, claim("exp", a.clock.Now().Add(-time.Minute).Unix())),
				refresh: a.idp.newRefreshToken(sub),
			}
		}
		recs := make([]*httptest.ResponseRecorder, sessions)
		var wg sync.WaitGroup
		for i, s := range all {
			wg.Go(func() {
				recs[i] = a.do("GET", "/api/v1/echo", withCookie("token", s.token), withCookie("refresh_token", s.refresh))
			})
		}
		wg.Wait()
		if n := a.idp.refreshCount(); n != ceiling {
			t.Fatalf("refresh calls = %d, want %d", n, ceiling)
		}
		served, refused := 0, 0
		for _, rec := range recs {
			switch rec.Code {
			case 200:
				served++
			case 503:
				refused++
				if rec.Header().Get("Retry-After") != "30" {
					t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
				}
				wantOnlyBackoff(t, rec)
			default:
				t.Fatalf("status %d", rec.Code)
			}
		}
		if served != ceiling || refused != sessions-ceiling {
			t.Fatalf("served %d, refused %d", served, refused)
		}
	})

	t.Run("requests joining an exchange in flight are not counted against the ceiling", func(t *testing.T) {
		w := newRefreshWorld(t, -time.Minute)
		w.svc.refresher.maxFlights = 1
		w.idp.refreshDelay = 100 * time.Millisecond
		var ok atomic.Int32
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				if w.request().Code == 200 {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 20 || w.idp.refreshCount() != 1 {
			t.Fatalf("served %d, calls %d", ok.Load(), w.idp.refreshCount())
		}
	})

	t.Run("refusals are logged a line a minute", func(t *testing.T) {
		logs := captureLogs(t)
		w := newRefreshWorld(t, -time.Minute)
		w.svc.refresher.maxFlights = 0
		for range 10 {
			w.request()
		}
		if n := strings.Count(logs.String(), "Refusing to start session renewals"); n != 1 {
			t.Fatalf("%d warnings:\n%s", n, logs.String())
		}
		w.clock.Advance(refreshLimitLogEvery)
		w.request()
		out := logs.String()
		if n := strings.Count(out, "Refusing to start session renewals"); n != 2 || !strings.Contains(out, "refused=10") {
			t.Fatalf("log:\n%s", out)
		}
		assertNoTokenIn(t, out, w.oldToken)
	})
}

func TestRefresherCeilingDirectly(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	r := newRefresher(func(ctx context.Context, _ string) (tokenResponse, error) {
		calls.Add(1)
		<-release
		return tokenResponse{AccessToken: "a", ExpiresIn: 60}, nil
	}, time.Now)
	r.maxFlights = 4

	results := make(chan refreshResult, 4)
	for i := range 4 {
		go func() {
			res, _ := r.refreshAs(t.Context(), fmt.Sprintf("rt-%d", i), "at", verifiedPayer(fmt.Sprintf("sub-%d", i)))
			results <- res
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// Every slot is taken: more distinct pairs, metered or not, are refused
	// at once, without waiting and without a call.
	for i := range 50 {
		res, ok := r.refreshAs(t.Context(), fmt.Sprintf("extra-%d", i), "at", verifiedPayer("someone"))
		if !ok || res.outcome != refreshRefused {
			t.Fatalf("extra %d: %+v %v", i, res, ok)
		}
	}
	if res, _ := r.refreshFor(t.Context(), "unmetered", "at"); res.outcome != refreshRefused {
		t.Fatalf("unmetered: %+v", res)
	}
	close(release)
	for range 4 {
		if res := <-results; res.outcome != refreshSucceeded {
			t.Fatalf("admitted: %+v", res)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("calls = %d", calls.Load())
	}
	// The slots come back.
	if res, _ := r.refreshFor(t.Context(), "after", "at"); res.outcome != refreshSucceeded {
		t.Fatalf("after: %+v", res)
	}
}

func TestRefresherForgetsEverything(t *testing.T) {
	c := newClock()
	r := newRefresher(func(_ context.Context, grant string) (tokenResponse, error) {
		if strings.HasPrefix(grant, "dead") {
			return tokenResponse{}, fmt.Errorf("%w: invalid_grant", errRefreshRejected)
		}
		return tokenResponse{AccessToken: "a", ExpiresIn: 1}, nil
	}, c.Now)
	for i := range 50 {
		r.refreshAs(t.Context(), fmt.Sprintf("dead-%d", i), "at", verifiedPayer(fmt.Sprintf("sub-%d", i)))
		r.refreshAs(t.Context(), fmt.Sprintf("live-%d", i), "at", verifiedPayer(fmt.Sprintf("sub-%d", i)))
	}
	size := func() (int, int, int, int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.flights), len(r.rejected), len(r.subjects), r.expiries.Len()
	}
	if f, rj, s, _ := size(); f != 100 || rj != 50 || s != 50 {
		t.Fatalf("flights %d, rejected %d, subjects %d", f, rj, s)
	}
	c.Advance(max(rejectedGrantMemory, subjectWindow))
	r.refreshFor(t.Context(), "one-more", "")
	if f, rj, s, e := size(); f != 1 || rj != 0 || s != 0 || e != 1 {
		t.Fatalf("flights %d, rejected %d, subjects %d, expiries %d", f, rj, s, e)
	}
}

func TestAllowance(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := allowance{burst: 3, every: time.Second}
	for i := range 3 {
		if !a.take(start) {
			t.Fatalf("take %d refused", i)
		}
	}
	if a.take(start) {
		t.Fatal("the burst is three")
	}
	if a.take(start.Add(999 * time.Millisecond)) {
		t.Fatal("refilled early")
	}
	if !a.take(start.Add(time.Second)) || a.take(start.Add(time.Second)) {
		t.Fatal("one second refills one")
	}
	// A clock that steps back refills nothing.
	if a.take(start) {
		t.Fatal("refilled by going back in time")
	}
	if !a.take(start.Add(time.Hour)) || !a.take(start.Add(time.Hour)) || !a.take(start.Add(time.Hour)) || a.take(start.Add(time.Hour)) {
		t.Fatal("a long wait refills to the burst and no further")
	}
}
