package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// elsewhere is where a redirect from identity would send a call. It records
// everything that reaches it.
type elsewhere struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string // method, path and body of each request
}

func newElsewhere(t *testing.T) *elsewhere {
	t.Helper()
	e := &elsewhere{}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.got = append(e.got, r.Method+" "+r.URL.Path+" "+string(body)+" "+r.Header.Get("Authorization"))
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"x","expires_in":3600,"refresh_token":"y","keys":[]}`))
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *elsewhere) requests() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.got...)
}

func redirectTo(status int, target string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Location", target)
		w.WriteHeader(status)
	}
}

func TestIdentityCallsDoNotFollowRedirects(t *testing.T) {
	ctx := context.Background()

	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusFound} {
		t.Run("a refresh answered "+http.StatusText(status)+" fails without re-sending the secret", func(t *testing.T) {
			a := newApp(t)
			away := newElsewhere(t)
			answer := redirectTo(status, away.srv.URL+"/steal")
			a.idp.mu.Lock()
			a.idp.tokenOverride = func(w http.ResponseWriter, _ url.Values) { answer(w) }
			a.idp.mu.Unlock()

			_, err := a.svc.idp.refresh(ctx, "the-refresh-token")
			if !errors.Is(err, errRedirectRefused) {
				t.Fatalf("err = %v, want errRedirectRefused", err)
			}
			if errors.Is(err, errRefreshRejected) {
				t.Fatal("a redirect must not read as identity ending the grant")
			}
			if strings.Contains(err.Error(), "steal") || strings.Contains(err.Error(), "the-refresh-token") {
				t.Fatalf("the error names the redirect or the token: %v", err)
			}
			if got := away.requests(); len(got) != 0 {
				t.Fatalf("the redirect was followed: %q", got)
			}
			if got := len(a.idp.requests()); got != 1 {
				t.Fatalf("identity's token endpoint saw %d requests, want 1", got)
			}

			// Through the refresher, it is an outage: the session is kept and
			// backed off, not ended.
			result, ok := a.svc.refresher.refresh(ctx, "another-refresh-token")
			if !ok || result.outcome != refreshFailed {
				t.Fatalf("outcome = %v (ok %v), want refreshFailed", result.outcome, ok)
			}
			if got := away.requests(); len(got) != 0 {
				t.Fatalf("the redirect was followed: %q", got)
			}
		})
	}

	t.Run("a code exchange answered with a redirect fails without re-sending the secret", func(t *testing.T) {
		a := newApp(t)
		away := newElsewhere(t)
		answer := redirectTo(http.StatusTemporaryRedirect, away.srv.URL+"/steal")
		a.idp.mu.Lock()
		a.idp.tokenOverride = func(w http.ResponseWriter, _ url.Values) { answer(w) }
		a.idp.mu.Unlock()
		_, err := a.svc.idp.exchangeCode(ctx, "code", "verifier", testBase+"/oauth/callback")
		if !errors.Is(err, errRedirectRefused) {
			t.Fatalf("err = %v, want errRedirectRefused", err)
		}
		if got := away.requests(); len(got) != 0 {
			t.Fatalf("the redirect was followed: %q", got)
		}
	})

	t.Run("userinfo answered with a redirect fails without re-sending the access token", func(t *testing.T) {
		a := newApp(t)
		away := newElsewhere(t)
		a.idp.mu.Lock()
		a.idp.userinfoOverride = func(w http.ResponseWriter, _ *http.Request) {
			redirectTo(http.StatusFound, away.srv.URL+"/steal")(w)
		}
		a.idp.mu.Unlock()
		_, err := a.svc.idp.userInfo(ctx, "an-access-token")
		if !errors.Is(err, errRedirectRefused) {
			t.Fatalf("err = %v, want errRedirectRefused", err)
		}
		if got := away.requests(); len(got) != 0 {
			t.Fatalf("the redirect was followed: %q", got)
		}
	})

	t.Run("a key set answered with a redirect is an outage, and the redirect is not followed", func(t *testing.T) {
		w := newValidatorWorld(t)
		away := newElsewhere(t)
		w.setJWKS(func(rw http.ResponseWriter, _ *http.Request) {
			redirectTo(http.StatusFound, away.srv.URL+"/keys")(rw)
		})
		_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
		if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrKeysUnreachable only", err)
		}
		if got := away.requests(); len(got) != 0 {
			t.Fatalf("the redirect was followed: %q", got)
		}
	})

	t.Run("the server's own client, built with no HTTPClient, refuses too", func(t *testing.T) {
		away := newElsewhere(t)
		idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			redirectTo(http.StatusTemporaryRedirect, away.srv.URL+"/steal")(w)
		}))
		t.Cleanup(idp.Close)
		svc := New(Options{Config: baseConfig(idp.URL), Users: NewMemoryUserStore()})
		t.Cleanup(svc.Wait)
		if _, err := svc.idp.refresh(ctx, "the-refresh-token"); !errors.Is(err, errRedirectRefused) {
			t.Fatalf("err = %v, want errRedirectRefused", err)
		}
		if got := away.requests(); len(got) != 0 {
			t.Fatalf("the redirect was followed: %q", got)
		}
	})
}

func TestRefuseRedirects(t *testing.T) {
	t.Run("the default client has a timeout inside the request deadline", func(t *testing.T) {
		c := refuseRedirects(nil)
		if c.Timeout != idpClientTimeout || c.Timeout <= 0 || c.Timeout >= 30*time.Second {
			t.Fatalf("Timeout = %v", c.Timeout)
		}
		for _, d := range []time.Duration{jwksTimeout, signInCallTimeout, refreshTimeout} {
			if d >= c.Timeout {
				t.Fatalf("a per-call deadline (%v) is not inside the client's backstop (%v)", d, c.Timeout)
			}
		}
		if c.CheckRedirect == nil {
			t.Fatal("no redirect policy")
		}
	})

	t.Run("a given client is copied, not changed", func(t *testing.T) {
		transport := &http.Transport{}
		given := &http.Client{Transport: transport, Timeout: 3 * time.Second}
		c := refuseRedirects(given)
		if given.CheckRedirect != nil {
			t.Fatal("the caller's client was changed")
		}
		if c == given || c.Transport != transport || c.Timeout != 3*time.Second || c.CheckRedirect == nil {
			t.Fatalf("copy = %+v", c)
		}
	})
}
