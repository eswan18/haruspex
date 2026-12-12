package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// setJWKS makes the fake IdP answer the key set request with serve (nil: the
// real key set).
func (w validatorWorld) setJWKS(serve http.HandlerFunc) {
	w.idp.mu.Lock()
	defer w.idp.mu.Unlock()
	w.idp.jwksOverride = serve
}

// waitForFetch waits for the key set fetch in flight, if any, to finish.
func waitForFetch(t *testing.T, s *keySet) {
	t.Helper()
	s.mu.Lock()
	call := s.inflight
	s.mu.Unlock()
	if call == nil {
		return
	}
	select {
	case <-call.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the key set fetch did not finish")
	}
}

func inflight(s *keySet) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight != nil
}

func failing(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusServiceUnavailable) }

// Decision 79: the last good key set outlives a failed refetch, for a while.
func TestKeySetKeepsTheLastSetThroughAnOutage(t *testing.T) {
	ctx := context.Background()

	// validate checks a freshly minted token, so expiry never decides.
	validate := func(w validatorWorld) error {
		_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
		return err
	}

	t.Run("serves the stale set for the grace period, then drops it", func(t *testing.T) {
		logs := captureLogs(t)
		w := newValidatorWorld(t)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		w.setJWKS(failing)

		// The cache ages out; the refetch is tried while the request waits,
		// fails, and the old set is used.
		w.clock.Advance(jwksMaxAge)
		if err := validate(w); err != nil {
			t.Fatalf("first request past the cache's life: %v", err)
		}
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times, want 2", got)
		}
		if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "still using the last set fetched") {
			t.Fatalf("no warning about the stale set: %s", logs.String())
		}

		// Inside the retry interval nothing asks identity again.
		for i := 0; i < 5; i++ {
			if err := validate(w); err != nil {
				t.Fatal(err)
			}
		}
		if got := w.idp.hits(); got != 2 {
			t.Fatalf("JWKS fetched %d times inside the retry interval, want 2", got)
		}

		// After it, one request starts a retry in the background.
		w.clock.Advance(jwksRetryInterval)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		waitForFetch(t, w.v.keys)
		if got := w.idp.hits(); got != 3 {
			t.Fatalf("JWKS fetched %d times after the retry interval, want 3", got)
		}

		// The last moment of the grace period.
		w.clock.Advance(jwksStaleGrace - jwksRetryInterval - time.Second)
		if err := validate(w); err != nil {
			t.Fatalf("one second before the grace runs out: %v", err)
		}
		waitForFetch(t, w.v.keys)
		before := w.idp.hits()

		// And past it: the set is no longer used, and each request waits on
		// a fetch, as with no set at all.
		w.clock.Advance(time.Second)
		for i := 0; i < 2; i++ {
			err := validate(w)
			if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
				t.Fatalf("past the grace: err = %v, want ErrKeysUnreachable only", err)
			}
		}
		if got := w.idp.hits(); got != before+2 {
			t.Fatalf("JWKS fetched %d times, want %d (one per request)", got, before+2)
		}
		if n := strings.Count(logs.String(), "now too old to use"); n != 1 {
			t.Fatalf("the expiry was logged %d times, want once: %s", n, logs.String())
		}

		// identity comes back.
		w.setJWKS(nil)
		if err := validate(w); err != nil {
			t.Fatalf("after identity recovered: %v", err)
		}
		if !strings.Contains(logs.String(), "Fetched identity's signing keys again after failing") {
			t.Fatalf("no recovery line: %s", logs.String())
		}
	})

	t.Run("a background retry that succeeds ends the outage", func(t *testing.T) {
		logs := captureLogs(t)
		w := newValidatorWorld(t)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		w.setJWKS(failing)
		w.clock.Advance(jwksMaxAge)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}

		// identity comes back having rotated its key, and the new one is
		// published.
		w.setJWKS(nil)
		w.idp.rotate("key-2", true)
		w.clock.Advance(jwksRetryInterval)
		// This request still holds only the old set: its kid is unknown, and
		// identity failed moments ago in the set's view, so no verdict.
		// It starts the background retry on its way.
		_, err := w.v.ValidateSession(ctx, w.idp.sessionToken(subPat))
		if err != nil && !errors.Is(err, ErrKeysUnreachable) {
			t.Fatalf("err = %v, want success or ErrKeysUnreachable", err)
		}
		waitForFetch(t, w.v.keys)
		if err := validate(w); err != nil {
			t.Fatalf("after the background retry: %v", err)
		}
		if !strings.Contains(logs.String(), "Fetched identity's signing keys again after failing") {
			t.Fatalf("no recovery line: %s", logs.String())
		}
		// The set is fresh again: the next ten minutes need no fetch.
		hits := w.idp.hits()
		w.clock.Advance(jwksMaxAge - time.Second)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		if got := w.idp.hits(); got != hits {
			t.Fatalf("JWKS fetched %d times, want %d", got, hits)
		}
	})

	t.Run("no request waits on identity once the stale set is in use", func(t *testing.T) {
		w := newValidatorWorld(t)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		w.setJWKS(failing)
		w.clock.Advance(jwksMaxAge)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}

		// Now identity hangs.
		release := make(chan struct{})
		w.setJWKS(func(rw http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			rw.WriteHeader(http.StatusServiceUnavailable)
		})
		w.clock.Advance(jwksRetryInterval)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		if !inflight(w.v.keys) {
			t.Fatal("the request returned, but no retry was started")
		}
		// The request above came back while the retry was still hanging.
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		close(release)
		waitForFetch(t, w.v.keys)
	})

	t.Run("an unknown kid while the stale set is in use is an outage, and asks no one", func(t *testing.T) {
		w := newValidatorWorld(t)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		w.setJWKS(failing)
		w.clock.Advance(jwksMaxAge)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		hits := w.idp.hits()
		_, err := w.v.ValidateBearer(ctx, w.idp.bearerToken(subPat, "haruspex:read", header("kid", "key-9")))
		if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrKeysUnreachable only", err)
		}
		if got := w.idp.hits(); got != hits {
			t.Fatalf("JWKS fetched %d times, want %d", got, hits)
		}
	})

	t.Run("a token the stale set refuses is still refused", func(t *testing.T) {
		w := newValidatorWorld(t)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		w.setJWKS(failing)
		w.clock.Advance(jwksMaxAge)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
		forged := signES256(t, newKey(t), map[string]any{"alg": "ES256", "kid": w.idp.kid},
			map[string]any{"iss": testIssuer, "aud": testAudience, "sub": subPat, "exp": w.clock.Now().Unix() + 60})
		_, err := w.v.ValidateSession(ctx, forged)
		wantInvalid(t, err)
	})

	t.Run("with no set ever fetched, nothing changes: 503 now, recovery on the next request", func(t *testing.T) {
		w := newValidatorWorld(t)
		w.setJWKS(failing)
		for i := 0; i < 3; i++ {
			if err := validate(w); !errors.Is(err, ErrKeysUnreachable) {
				t.Fatalf("err = %v, want ErrKeysUnreachable", err)
			}
		}
		if got := w.idp.hits(); got != 3 {
			t.Fatalf("JWKS fetched %d times, want one per request", got)
		}
		w.setJWKS(nil)
		if err := validate(w); err != nil {
			t.Fatal(err)
		}
	})
}

// panicTransport panics on every request, standing in for a bug anywhere on
// the fetch's path.
type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) { panic("transport exploded") }

func TestKeySetFetchPanicIsRecovered(t *testing.T) {
	logs := captureLogs(t)
	w := newValidatorWorld(t, func(c *ValidatorConfig) {
		c.HTTPClient = &http.Client{Transport: panicTransport{}}
	})
	// Twice: the first fetch must have released its slot, or the second
	// would wait for ever.
	for i := 0; i < 2; i++ {
		_, err := w.v.ValidateSession(context.Background(), w.idp.sessionToken(subPat))
		if !errors.Is(err, ErrKeysUnreachable) || errors.Is(err, ErrInvalidToken) {
			t.Fatalf("err = %v, want ErrKeysUnreachable only", err)
		}
	}
	if !strings.Contains(logs.String(), "Fetching identity's signing keys panicked") ||
		!strings.Contains(logs.String(), "transport exploded") {
		t.Fatalf("the panic was not logged: %s", logs.String())
	}
}

// A set that grew old because nobody signed in for a while is refetched
// quietly, with no talk of an outage.
func TestKeySetAfterAQuietSpellIsRefetchedWithoutAlarm(t *testing.T) {
	logs := captureLogs(t)
	w := newValidatorWorld(t)
	if _, err := w.v.ValidateSession(context.Background(), w.idp.sessionToken(subPat)); err != nil {
		t.Fatal(err)
	}
	w.clock.Advance(jwksMaxAge + jwksStaleGrace + time.Hour)
	if _, err := w.v.ValidateSession(context.Background(), w.idp.sessionToken(subPat)); err != nil {
		t.Fatal(err)
	}
	if got := w.idp.hits(); got != 2 {
		t.Fatalf("JWKS fetched %d times, want 2", got)
	}
	if strings.Contains(logs.String(), "level=WARN") || strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("log = %s", logs.String())
	}
}
