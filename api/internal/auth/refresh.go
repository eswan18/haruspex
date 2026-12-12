package auth

import (
	"container/heap"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// refreshOutcome is how an attempt to refresh ended, in the proxy's three
// classes (platform.md section 2.5), plus a fourth for an attempt this
// process declined to start.
//
// The values are stored (savedRefresh, refresh_pg.go): never renumber them.
type refreshOutcome int

const (
	// refreshFailed: no verdict on the session. Keep the cookies, back off.
	refreshFailed refreshOutcome = iota
	// refreshSucceeded: new tokens.
	refreshSucceeded
	// refreshRejected: identity ended the grant. The session is over.
	refreshRejected
	// refreshRefused: this process would not start another exchange (one of
	// the limits below). Nothing was sent anywhere and nothing is known about
	// the session; the caller treats it as a failure without a verdict.
	refreshRefused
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
	// rejectedGrantMemory is how long a refresh token identity refused is
	// answered "rejected" here without asking identity again, whatever access
	// token comes with it. A refused grant never comes back to life, and the
	// browser that held it has had its cookies cleared, so only a replay
	// presents it again (DECISIONS.md, 81).
	rejectedGrantMemory = 15 * time.Minute
)

// The limits on starting exchanges (DECISIONS.md, 81). Each exchange costs a
// write to browser_refresh_claims, a call to identity's token endpoint with
// the client secret, and a second write; before these limits anyone could
// buy one with a random refresh_token cookie.
const (
	// maxRefreshFlights bounds the exchanges in progress in this process.
	// Requests that join one already in progress are not counted.
	maxRefreshFlights = 16
	// A verified subject may start exchanges for at most this many distinct
	// refresh tokens in any window. A browser presents one refresh token per
	// access token, so this is one per device the reader renews on.
	maxGrantsPerSubject = 6
	subjectWindow       = 10 * time.Minute
	// The allowance for exchanges whose access token could not be verified:
	// a browser holding only a refresh_token cookie (until lonePairsAcceptedUntil)
	// or any browser while identity's keys are unreachable. It refills at one
	// every unverifiedEvery, up to unverifiedBurst, per process.
	unverifiedBurst = 30
	unverifiedEvery = 2 * time.Second
	// Bounds on the bookkeeping itself.
	maxRememberedRejections = 4096
	maxTrackedSubjects      = 4096
)

// lonePairsAcceptedUntil is when a refresh_token cookie with no token cookie
// stops being renewed. Before pull request #347 (merged 2026-12-09 UTC) the
// token cookie lived only as long as the access token (an hour) while the
// refresh_token cookie lived 30 days, so a reader who has not been back since
// that change reached prod holds a refresh token alone. Nothing written since
// leaves one: both cookies are written together for 30 days. By this date
// every such cookie, and the refresh token in it, has expired, if #347 reached
// prod by 2026-12-16; see DECISIONS.md, 81.
var lonePairsAcceptedUntil = time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)

// refreshLimitLogEvery spaces out the warning that exchanges are being
// refused, so that a flood of refused requests is one line a minute.
const refreshLimitLogEvery = time.Minute

// payer is who a new exchange is charged to.
type payer struct {
	// metered is false only for refreshFor's callers (tests), which are
	// subject to the flight limit alone.
	metered bool
	// subject is identity's subject from a verified access token; "" when
	// the token could not be verified, which draws on the shared allowance.
	subject string
}

// verifiedPayer charges an exchange to the subject of a verified token.
func verifiedPayer(subject string) payer { return payer{metered: true, subject: subject} }

// unverifiedPayer charges an exchange to the shared unverified allowance.
var unverifiedPayer = payer{metered: true}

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

	// The limits. newRefresher sets them; tests change them.
	maxFlights int
	// loneUntil is lonePairsAcceptedUntil; the middleware reads it.
	loneUntil time.Time

	mu      sync.Mutex
	flights map[[sha256.Size]byte]*refreshFlight
	// rejected holds, by grantDigest, until when a grant identity refused
	// is answered from memory.
	rejected map[[sha256.Size]byte]time.Time
	// subjects holds each verified subject's spending in its window, by
	// subjectDigest.
	subjects map[[sha256.Size]byte]*subjectSpend
	// expiries orders every remembered entry above by when it lapses, so a
	// call forgets what has lapsed without looking at anything else.
	expiries   expiryHeap
	active     int
	unverified allowance
	// refusals counts refused exchanges since the last warning about them.
	refusals     int
	refusalsLogs time.Time
}

type refreshFlight struct {
	done    chan struct{}
	result  refreshResult
	expires time.Time // zero while in flight
}

type subjectSpend struct {
	grants [][sha256.Size]byte
	until  time.Time
}

func newRefresher(call func(context.Context, string) (tokenResponse, error), now func() time.Time) *refresher {
	return &refresher{
		call: call, now: now,
		maxFlights: maxRefreshFlights,
		loneUntil:  lonePairsAcceptedUntil,
		flights:    map[[sha256.Size]byte]*refreshFlight{},
		rejected:   map[[sha256.Size]byte]time.Time{},
		subjects:   map[[sha256.Size]byte]*subjectSpend{},
		unverified: allowance{burst: unverifiedBurst, every: unverifiedEvery},
	}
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
//
// It is unmetered apart from the flight limit. The middleware calls
// refreshAs, which charges the exchange to someone.
func (r *refresher) refreshFor(ctx context.Context, refreshToken, accessToken string) (result refreshResult, ok bool) {
	return r.refreshAs(ctx, refreshToken, accessToken, payer{})
}

// refreshAs is refreshFor with a new exchange charged to p. When a limit
// stops it, the result is refreshRefused and nothing was started.
func (r *refresher) refreshAs(ctx context.Context, refreshToken, accessToken string, p payer) (result refreshResult, ok bool) {
	if accessToken == "" && r.shared != nil {
		accessToken = rand.Text()
	}
	// The maps are keyed by digests so that they never hold either token.
	// The length prefix keeps two different pairs from running together.
	key := refreshPairHash(refreshToken, accessToken)
	grant := grantDigest(refreshToken)

	r.mu.Lock()
	now := r.now()
	r.forget(now)
	flight, found := r.flights[key]
	if !found {
		if until, dead := r.rejected[grant]; dead && now.Before(until) {
			r.mu.Unlock()
			return refreshResult{outcome: refreshRejected, err: fmt.Errorf("%w (remembered)", errRefreshRejected)}, true
		}
		if !r.admit(now, grant, p) {
			r.refusals++
			report := 0
			if now.Sub(r.refusalsLogs) >= refreshLimitLogEvery {
				report, r.refusals, r.refusalsLogs = r.refusals, 0, now
			}
			r.mu.Unlock()
			if report > 0 {
				slog.WarnContext(ctx, "Refusing to start session renewals: a renewal limit is reached",
					"operation", "auth.refresh", "refused", report)
			}
			return refreshResult{outcome: refreshRefused, err: errors.New("renewal limit reached")}, true
		}
		flight = &refreshFlight{done: make(chan struct{})}
		r.flights[key] = flight
		r.active++
		// The call runs on its own, not on the first request's context:
		// that request being cancelled must not fail the others waiting,
		// and must not abandon a refresh identity may already have honoured.
		go r.run(flight, key, grant, refreshToken, accessToken)
	}
	r.mu.Unlock()

	select {
	case <-flight.done:
		return flight.result, true
	case <-ctx.Done():
		return refreshResult{}, false
	}
}

// admit decides whether a new exchange may start, and charges p for it.
// Called with r.mu held.
func (r *refresher) admit(now time.Time, grant [sha256.Size]byte, p payer) bool {
	if r.active >= r.maxFlights {
		return false
	}
	if !p.metered {
		return true
	}
	if p.subject == "" {
		return r.unverified.take(now)
	}
	id := subjectDigest(p.subject)
	spend := r.subjects[id]
	if spend == nil {
		if len(r.subjects) >= maxTrackedSubjects {
			return false
		}
		spend = &subjectSpend{until: now.Add(subjectWindow)}
		r.subjects[id] = spend
		heap.Push(&r.expiries, expiry{kind: expirySubject, key: id, at: spend.until})
	}
	// The same refresh token again (a retry after a failure) costs nothing
	// more: the budget counts distinct grants.
	if slices.Contains(spend.grants, grant) {
		return true
	}
	if len(spend.grants) >= maxGrantsPerSubject {
		return false
	}
	spend.grants = append(spend.grants, grant)
	return true
}

// forget drops every remembered entry that has lapsed by now. Called with
// r.mu held. Each entry is looked at once, when its time comes; an entry
// that was replaced or extended since is left alone.
func (r *refresher) forget(now time.Time) {
	for r.expiries.Len() > 0 && !now.Before(r.expiries[0].at) {
		e := heap.Pop(&r.expiries).(expiry)
		switch e.kind {
		case expiryFlight:
			if f, ok := r.flights[e.key]; ok && !f.expires.IsZero() && !now.Before(f.expires) {
				delete(r.flights, e.key)
			}
		case expiryRejected:
			if until, ok := r.rejected[e.key]; ok && !now.Before(until) {
				delete(r.rejected, e.key)
			}
		case expirySubject:
			if s, ok := r.subjects[e.key]; ok && !now.Before(s.until) {
				delete(r.subjects, e.key)
			}
		}
	}
}

func refreshPairHash(grant, proof string) [sha256.Size]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("haruspex/browser-refresh/v1:%d:%s%s", len(grant), grant, proof)))
}

func grantDigest(grant string) [sha256.Size]byte {
	return sha256.Sum256([]byte("haruspex/refresh-grant/v1:" + grant))
}

func subjectDigest(subject string) [sha256.Size]byte {
	return sha256.Sum256([]byte("haruspex/refresh-subject/v1:" + subject))
}

func (r *refresher) run(flight *refreshFlight, key, grant [sha256.Size]byte, refreshToken, proof string) {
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
		now := r.now()
		flight.result = result
		flight.expires = now.Add(memory)
		heap.Push(&r.expiries, expiry{kind: expiryFlight, key: key, at: flight.expires})
		r.active--
		if result.outcome == refreshRejected {
			if _, known := r.rejected[grant]; known || len(r.rejected) < maxRememberedRejections {
				until := now.Add(rejectedGrantMemory)
				r.rejected[grant] = until
				heap.Push(&r.expiries, expiry{kind: expiryRejected, key: grant, at: until})
			}
		}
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

// allowance is a token bucket: up to burst at once, refilled at one per
// every. The zero time means full.
type allowance struct {
	burst  float64
	every  time.Duration
	tokens float64
	at     time.Time
}

func (a *allowance) take(now time.Time) bool {
	switch {
	case a.at.IsZero():
		a.tokens = a.burst
		a.at = now
	case now.After(a.at):
		a.tokens = min(a.burst, a.tokens+float64(now.Sub(a.at))/float64(a.every))
		a.at = now
	}
	if a.tokens < 1 {
		return false
	}
	a.tokens--
	return true
}

type expiryKind uint8

const (
	expiryFlight expiryKind = iota
	expiryRejected
	expirySubject
)

type expiry struct {
	kind expiryKind
	key  [sha256.Size]byte
	at   time.Time
}

// expiryHeap is a min-heap of expiries by time (container/heap).
type expiryHeap []expiry

func (h expiryHeap) Len() int           { return len(h) }
func (h expiryHeap) Less(i, j int) bool { return h[i].at.Before(h[j].at) }
func (h expiryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *expiryHeap) Push(x any)        { *h = append(*h, x.(expiry)) }
func (h *expiryHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}
