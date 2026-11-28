package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// The remote key set's timings are those of jose's createRemoteJWKSet, which
// the old app used with its defaults (platform.md section 2.6, quirk 16).
const (
	// jwksMaxAge is how long fetched keys are used before being fetched
	// again. Stale keys are never used: if the refetch fails, the answer is
	// "unreachable", as it was.
	jwksMaxAge = 10 * time.Minute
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
// unparseable or malformed body) is reported wrapped in ErrKeysUnreachable so
// a bearer caller can be told "retry" and not "your token is bad".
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
	s.mu.Lock()
	fresh := !s.fetchedAt.IsZero() && s.now().Sub(s.fetchedAt) < jwksMaxAge
	s.mu.Unlock()
	if !fresh {
		if err := s.reload(ctx); err != nil {
			return nil, err
		}
	}

	key, err := s.match(kid)
	if !errors.Is(err, errNoMatchingKey) {
		return key, err
	}
	// An unknown kid may mean identity rotated its key since the last
	// fetch. Look again, unless we looked moments ago.
	s.mu.Lock()
	cooling := !s.fetchedAt.IsZero() && s.now().Sub(s.fetchedAt) < jwksCooldown
	s.mu.Unlock()
	if cooling {
		return nil, errNoMatchingKey
	}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s.match(kid)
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
	call := s.inflight
	if call == nil {
		call = &jwksFetch{done: make(chan struct{})}
		s.inflight = call
		go s.fetch(call)
	}
	s.mu.Unlock()

	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return fmt.Errorf("%w: %v", ErrKeysUnreachable, ctx.Err())
	}
}

func (s *keySet) fetch(call *jwksFetch) {
	keys, err := s.download()
	s.mu.Lock()
	if err == nil {
		s.keys = keys
		s.fetchedAt = s.now()
	}
	s.inflight = nil
	s.mu.Unlock()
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
		return nil, fmt.Errorf("fetching the key set: %w", err)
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
