package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"
)

// refreshOutcome is how an attempt to refresh ended, in the proxy's three
// classes (platform.md section 2.5).
type refreshOutcome int

const (
	// refreshFailed: no verdict on the session. Keep the cookies, back off.
	refreshFailed refreshOutcome = iota
	// refreshSucceeded: new tokens.
	refreshSucceeded
	// refreshRejected: identity ended the grant. The session is over.
	refreshRejected
)

type refreshResult struct {
	outcome refreshOutcome
	tokens  tokenResponse
	err     error // for the log; never contains a token
}

// How long a finished refresh is remembered, by outcome. The memory is what
// makes "never spend one refresh token twice in this process" true for
// requests that arrive just AFTER the refresh finished but were sent before
// the browser had the new cookies: they get the same result, not a second
// call that identity would read as theft and answer by revoking the sign-in.
const (
	// refreshMemory covers the requests a page sent before the browser had
	// the new cookies, and little more. While it lasts, this process answers
	// a spent refresh token that identity itself would have refused, so it
	// is short, and it only answers a request that also presents the same
	// access token as the request that started the refresh (see refreshFor):
	// a refresh token on its own gets nothing from the memory.
	refreshMemory = 10 * time.Second
	// refreshFailureMemory is the process-side twin of the 30 s
	// refresh_backoff cookie: after a failure that says nothing about the
	// session (which may have been a timeout on a refresh that identity did
	// complete), the same token is not tried again for this long.
	refreshFailureMemory = backoffMaxAge * time.Second
)

// refresher collapses refreshes of the same refresh token: concurrent
// requests carrying it share one call to identity and all receive the same
// result.
//
// identity's refresh tokens are single-use and reuse revokes the whole
// sign-in. Production also claims the grant across replicas before the exchange.
type refresher struct {
	call   func(ctx context.Context, refreshToken string) (tokenResponse, error)
	now    func() time.Time
	shared *sharedRefresh

	mu      sync.Mutex
	flights map[[sha256.Size]byte]*refreshFlight
}

type refreshFlight struct {
	done    chan struct{}
	result  refreshResult
	expires time.Time // zero while in flight
}

func newRefresher(call func(context.Context, string) (tokenResponse, error), now func() time.Time) *refresher {
	return &refresher{call: call, now: now, flights: map[[sha256.Size]byte]*refreshFlight{}}
}

// refresh returns the result of refreshing refreshToken, starting the call
// to identity only if none is in flight or remembered for that token. ok is
// false when ctx ended before a result was available; the caller then
// changes nothing.
func (r *refresher) refresh(ctx context.Context, refreshToken string) (result refreshResult, ok bool) {
	return r.refreshFor(ctx, refreshToken, "")
}

// refreshFor is refresh for a request that also presented accessToken, the
// expiring session cookie. A result is shared only between requests that
// present the same pair, which is what one browser's burst of requests
// looks like. Someone holding only a stolen refresh token cannot collect the
// new tokens from the memory; they start their own call, and identity
// answers a spent token as it always has.
func (r *refresher) refreshFor(ctx context.Context, refreshToken, accessToken string) (result refreshResult, ok bool) {
	if accessToken == "" && r.shared != nil {
		accessToken = rand.Text()
	}
	// The map is keyed by a digest so that it never holds either token. The
	// length prefix keeps two different pairs from running together.
	key := refreshPairHash(refreshToken, accessToken)

	r.mu.Lock()
	now := r.now()
	for k, f := range r.flights {
		if !f.expires.IsZero() && !now.Before(f.expires) {
			delete(r.flights, k)
		}
	}
	flight, found := r.flights[key]
	if !found {
		flight = &refreshFlight{done: make(chan struct{})}
		r.flights[key] = flight
		// The call runs on its own, not on the first request's context:
		// that request being cancelled must not fail the others waiting,
		// and must not abandon a refresh identity may already have honoured.
		go r.run(flight, refreshToken, accessToken)
	}
	r.mu.Unlock()

	select {
	case <-flight.done:
		return flight.result, true
	case <-ctx.Done():
		return refreshResult{}, false
	}
}

func refreshPairHash(grant, proof string) [sha256.Size]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("haruspex/browser-refresh/v1:%d:%s%s", len(grant), grant, proof)))
}

func (r *refresher) run(flight *refreshFlight, refreshToken, proof string) {
	result := refreshResult{outcome: refreshFailed, err: errors.New("refresh did not complete")}
	defer func() {
		// A panic in the call must not take the process down from this
		// goroutine, nor leave the waiters waiting.
		if rec := recover(); rec != nil {
			result = refreshResult{outcome: refreshFailed, err: errors.New("refresh panicked")}
		}
		memory := refreshMemory
		if result.outcome == refreshFailed {
			memory = refreshFailureMemory
		}
		r.mu.Lock()
		flight.result = result
		flight.expires = r.now().Add(memory)
		r.mu.Unlock()
		close(flight.done)
	}()

	var tokens tokenResponse
	var err error
	if r.shared != nil {
		tokens, err = r.shared.run(context.Background(), refreshToken, proof)
	} else {
		tokens, err = r.call(context.Background(), refreshToken)
	}
	switch {
	case err == nil:
		result = refreshResult{outcome: refreshSucceeded, tokens: tokens}
	case errors.Is(err, errRefreshRejected):
		result = refreshResult{outcome: refreshRejected, err: err}
	default:
		result = refreshResult{outcome: refreshFailed, err: err}
	}
}
