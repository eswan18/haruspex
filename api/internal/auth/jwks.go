package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// The remote key set's timings are those of jose's createRemoteJWKSet, which
// the old app used with its defaults (platform.md section 2.6, quirk 16),
// except that a set whose refetch fails is kept for a while (DECISIONS.md,
// 79).
const (
	// jwksMaxAge is how long fetched keys are used before being fetched
	// again. The refetch is made while the request waits, as it was.
	jwksMaxAge = 10 * time.Minute
	// jwksStaleGrace is how much longer than jwksMaxAge the last good set
	// is still used while identity cannot be reached. The old app (and this
	// port, until decision 79) dropped it at once, so an identity restart
	// that outlasted the cache answered every signed-in request 503.
	//
	// An hour because identity's access tokens live an hour: every token in
	// existence when identity went away has expired by the end of it, and
	// while identity is down it issues no new ones. Keeping the set longer
	// would serve nobody, and the bound matters: a key identity has rotated
	// out and revoked is honoured here for at most jwksMaxAge plus this
	// long after the last successful fetch, and only while the fetch keeps
	// failing.
	jwksStaleGrace = time.Hour
	// jwksRetryInterval is how often the set is asked for again after a
	// failed fetch while the last good set is still being used. Those
	// retries run in the background; no request waits on them.
	jwksRetryInterval = 30 * time.Second
	// jwksCooldown stops a stream of tokens with unknown key ids from
	// turning into a stream of fetches: after a successful fetch, an unknown
	// kid does not trigger another one for this long.
	jwksCooldown = 30 * time.Second
	// jwksTimeout bounds one fetch.
	jwksTimeout = 5 * time.Second
	// jwksMaxBytes bounds the response read. Identity's set is a few
	// hundred bytes.
	jwksMaxBytes = 1 << 20
)

// errNoMatchingKey means the key set was read but has no key for the token.
// It is a verdict on the token (jose's ERR_JWKS_NO_MATCHING_KEY), not an
// outage.
var errNoMatchingKey = errors.New("no key in the set matches the token")

// errMultipleKeys means the token names no kid and more than one key could
// have signed it (jose's ERR_JWKS_MULTIPLE_MATCHING_KEYS). Also a verdict on
// the token.
var errMultipleKeys = errors.New("several keys in the set match the token")

// keySet is identity's signing keys, fetched from
// {IDP_BASE_URL}/.well-known/jwks.json and cached in the process.
//
// Any failure to obtain a usable set (network error, timeout, non-200,
// a redirect, unparseable or malformed body) is reported wrapped in
// ErrKeysUnreachable so a bearer caller can be told "retry" and not "your
// token is bad".
//
// The set's life, by its age (the time since the last successful fetch):
//
//   - under jwksMaxAge: used as it is.
//   - from jwksMaxAge: refetched while the request waits. If that fails, the
//     old set goes on being used ("stale"), and from then on it is asked for
//     again in the background at most every jwksRetryInterval, so no request
//     waits on an identity that is down.
//   - from jwksMaxAge + jwksStaleGrace: no longer used. Every request then
//     waits on a fetch, exactly as when no set has ever been fetched, and
//     fails with ErrKeysUnreachable when it does.
type keySet struct {
	url    string
	client *http.Client
	now    func() time.Time
	// timeout bounds one fetch; jwksTimeout unless a test shortens it.
	timeout time.Duration

	mu        sync.Mutex
	keys      []jose.JSONWebKey
	fetchedAt time.Time // last successful fetch; zero when never
	inflight  *jwksFetch
	// failingSince is the first failed fetch since the last successful one,
	// lastFailure the latest; both zero while fetches succeed.
	failingSince time.Time
	lastFailure  time.Time
	// expiredLogged notes that the stale set's grace ran out and was said
	// so, to say it once per outage.
	expiredLogged bool
}

type jwksFetch struct {
	done chan struct{}
	err  error
}

func newKeySet(idpBaseURL string, client *http.Client, now func() time.Time) *keySet {
	return &keySet{url: jwksURL(idpBaseURL), client: client, now: now, timeout: jwksTimeout}
}

// jwksURL mirrors new URL("/.well-known/jwks.json", IDP_BASE_URL): the path
// replaces whatever path the base has.
func jwksURL(base string) string {
	const path = "/.well-known/jwks.json"
	rest, ok := strings.CutPrefix(base, "https://")
	scheme := "https://"
	if !ok {
		rest, ok = strings.CutPrefix(base, "http://")
		scheme = "http://"
	}
	if !ok {
		return strings.TrimRight(base, "/") + path
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	return scheme + rest + path
}

// key returns the ES256 verification key for a token with the given kid
// ("" when the token names none).
func (s *keySet) key(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}

	key, err := s.match(kid)
	if !errors.Is(err, errNoMatchingKey) {
		return key, err
	}
	// An unknown kid may mean identity rotated its key since the last
	// fetch. Look again, unless we looked moments ago, or tried to and
	// failed moments ago.
	s.mu.Lock()
	now := s.now()
	cooling := !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < jwksCooldown
	failedRecently := !s.lastFailure.IsZero() && now.Sub(s.lastFailure) < jwksRetryInterval
	s.mu.Unlock()
	if cooling {
		return nil, errNoMatchingKey
	}
	if failedRecently {
		// No verdict on the token: its key may be one identity published
		// after the set in hand, and identity cannot be asked just now.
		return nil, fmt.Errorf("%w: the last fetch failed moments ago", ErrKeysUnreachable)
	}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s.match(kid)
}

// ensure makes sure there is a set to match against, fetching one when the
// set in hand is missing or old. It fails only when there is no set that may
// still be used; see keySet for the stages.
func (s *keySet) ensure(ctx context.Context) error {
	s.mu.Lock()
	now := s.now()
	age := now.Sub(s.fetchedAt)
	switch {
	case s.fetchedAt.IsZero():
		// Never fetched. Every request waits on a fetch (shared, one at a
		// time) until one succeeds; there is nothing to serve meanwhile, so
		// holding back a retry would only delay recovery.
		s.mu.Unlock()
		return s.reload(ctx)

	case age < jwksMaxAge:
		s.mu.Unlock()
		return nil

	case age >= jwksMaxAge+jwksStaleGrace:
		// The set's grace has run out: as though never fetched. That is
		// news only if fetches have been failing; after a quiet spell with
		// no requests at all it is just an old set, refetched below.
		say := !s.expiredLogged && !s.failingSince.IsZero()
		if say {
			s.expiredLogged = true
		}
		fetchedAt, failingSince := s.fetchedAt, s.failingSince
		s.mu.Unlock()
		if say {
			slog.Error("Identity's signing keys are still unreachable and the last set fetched is now too old to use: "+
				"signed-in requests fail until identity answers",
				"fetchedAt", fetchedAt, "failingSince", failingSince)
		}
		return s.reload(ctx)

	case s.lastFailure.IsZero():
		// Aged out, and the last fetch succeeded: refetch while the request
		// waits, as before. If that fails the set in hand is still good
		// enough; fetch has said so in the log.
		s.mu.Unlock()
		if err := s.reload(ctx); err != nil && !s.withinGrace() {
			return err
		}
		return nil

	default:
		// Stale, and identity failed us lately. Use the set in hand and ask
		// again in the background when the interval has passed.
		if now.Sub(s.lastFailure) >= jwksRetryInterval {
			s.startLocked()
		}
		s.mu.Unlock()
		return nil
	}
}

// withinGrace reports whether the set in hand may still be used.
func (s *keySet) withinGrace() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.fetchedAt.IsZero() && s.now().Sub(s.fetchedAt) < jwksMaxAge+jwksStaleGrace
}

func (s *keySet) match(kid string) (*ecdsa.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *ecdsa.PublicKey
	for i := range s.keys {
		k := &s.keys[i]
		pub, ok := k.Key.(*ecdsa.PublicKey)
		if !ok || pub.Curve != elliptic.P256() {
			continue
		}
		if kid != "" && k.KeyID != kid {
			continue
		}
		if k.Algorithm != "" && k.Algorithm != string(jose.ES256) {
			continue
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if found != nil {
			return nil, errMultipleKeys
		}
		found = pub
	}
	if found == nil {
		return nil, errNoMatchingKey
	}
	return found, nil
}

// reload fetches the set. Concurrent callers share one fetch, which runs on
// its own deadline so that one caller going away does not fail the others.
func (s *keySet) reload(ctx context.Context) error {
	s.mu.Lock()
	call := s.startLocked()
	s.mu.Unlock()

	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return fmt.Errorf("%w: %v", ErrKeysUnreachable, ctx.Err())
	}
}

// startLocked starts a fetch unless one is in flight, and returns it. The
// caller holds s.mu.
func (s *keySet) startLocked() *jwksFetch {
	if s.inflight == nil {
		s.inflight = &jwksFetch{done: make(chan struct{})}
		go s.fetch(s.inflight)
	}
	return s.inflight
}

// fetch runs on its own goroutine. A panic in it must not take the process
// down, nor leave the waiters waiting, so it is recovered, logged and
// reported as an outage.
func (s *keySet) fetch(call *jwksFetch) {
	var keys []jose.JSONWebKey
	var err error
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("Fetching identity's signing keys panicked",
				"panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
			keys, err = nil, fmt.Errorf("%w: the fetch panicked", ErrKeysUnreachable)
		}
		s.finish(call, keys, err)
	}()
	keys, err = s.download()
}

// finish records a fetch's outcome, says in the log when the set in hand is
// being kept over a failure or when fetching works again, and releases the
// waiters.
func (s *keySet) finish(call *jwksFetch, keys []jose.JSONWebKey, err error) {
	s.mu.Lock()
	now := s.now()
	fetchedAt, failingSince := s.fetchedAt, s.failingSince
	var keeping, recovered bool
	if err == nil {
		recovered = !s.failingSince.IsZero()
		s.keys, s.fetchedAt = keys, now
		s.failingSince, s.lastFailure, s.expiredLogged = time.Time{}, time.Time{}, false
	} else {
		if s.failingSince.IsZero() {
			s.failingSince = now
		}
		s.lastFailure = now
		keeping = !s.fetchedAt.IsZero() && now.Sub(s.fetchedAt) < jwksMaxAge+jwksStaleGrace
	}
	s.inflight = nil
	s.mu.Unlock()

	switch {
	case keeping:
		slog.Warn("Could not refetch identity's signing keys; still using the last set fetched",
			"error", err, "fetchedAt", fetchedAt, "usableUntil", fetchedAt.Add(jwksMaxAge+jwksStaleGrace),
			"retryEvery", jwksRetryInterval.String())
	case recovered:
		slog.Warn("Fetched identity's signing keys again after failing", "failingSince", failingSince)
	}
	call.err = err
	close(call.done)
}

func (s *keySet) download() (keys []jose.JSONWebKey, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%w: %v", ErrKeysUnreachable, err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, fmt.Errorf("building the key set request: %w", err)
	}
	req.Header.Set("Accept", "application/json, application/jwk-set+json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching the key set: %w", scrubURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching the key set: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBytes))
	if err != nil {
		return nil, fmt.Errorf("reading the key set: %w", err)
	}
	var doc struct {
		Keys *[]json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("the key set is not valid JSON")
	}
	if doc.Keys == nil {
		return nil, errors.New("the key set has no keys member")
	}
	for _, raw := range *doc.Keys {
		var k jose.JSONWebKey
		// A key this library cannot read (another type, a private use) is
		// skipped, not fatal: it could never verify an ES256 token anyway.
		if err := k.UnmarshalJSON(raw); err != nil {
			if !looksLikeObject(raw) {
				return nil, errors.New("the key set has a member that is not a key")
			}
			continue
		}
		keys = append(keys, k)
	}
	return keys, nil
}

func looksLikeObject(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "{")
}
