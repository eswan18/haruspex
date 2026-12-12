// Package auth is sign-in and sessions: validating identity's access tokens,
// resolving them to a caller, keeping a session alive by refreshing it,
// impersonation, the OAuth routes, and the session endpoints of the API.
//
// Browser credentials live in HttpOnly cookies. Replicas coordinate only when
// rotating a single-use Identity refresh token.
//
// Nothing here logs a token, a cookie value or a secret, or puts one in an
// error.
package auth

import (
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/db"
)

// Options builds a Service. Config and Users are required; the rest have
// defaults and exist so tests can substitute them.
type Options struct {
	Config config.Config
	Users  UserStore
	// HTTPClient makes every call to identity. Nil means a client with an
	// overall timeout of idpClientTimeout; each call also sets its own,
	// shorter deadline. Whichever client is used, it never follows a
	// redirect (see refuseRedirects).
	HTTPClient *http.Client
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Random supplies the OAuth state and PKCE verifier. Nil means
	// crypto/rand.
	Random io.Reader
}

// Service is the package's one long-lived object: the validator and its key
// cache, the refresh de-duplication, and the handlers. Create one per
// process.
type Service struct {
	cfg       config.Config
	users     UserStore
	validator *Validator
	idp       *idpClient
	refresher *refresher
	now       func() time.Time
	random    io.Reader

	// activeDays remembers the last UTC day recorded for each user, so the
	// database sees at most one write per user per day from this process.
	activeMu   sync.Mutex
	activeDays map[int64]string
	// background counts in-flight active-day writes; Wait waits for them.
	background sync.WaitGroup
}

// New builds a Service. It makes no network or database call.
func New(o Options) *Service {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	client := refuseRedirects(o.HTTPClient)
	random := o.Random
	if random == nil {
		random = rand.Reader
	}
	s := &Service{
		cfg:   o.Config,
		users: o.Users,
		validator: NewValidator(ValidatorConfig{
			IDPBaseURL:      o.Config.IDPBaseURL,
			Issuer:          o.Config.IDPPublicURL,
			SessionAudience: o.Config.IDPAudience,
			BearerResource:  o.Config.MCPResourceURL,
			HTTPClient:      client,
			Now:             now,
		}),
		idp: &idpClient{
			baseURL:      o.Config.IDPBaseURL,
			clientID:     o.Config.IDPClientID,
			clientSecret: o.Config.IDPClientSecret.Reveal(),
			http:         client,
		},
		now:        now,
		random:     random,
		activeDays: map[int64]string{},
	}
	s.refresher = newRefresher(s.idp.refresh, now)
	if strings.TrimSpace(o.Config.IDPAudience) == "" {
		// Said once, loudly: with this unset nobody can hold a session.
		slog.Error("IDP_AUDIENCE is not set: every session token will be refused and nobody can sign in. " +
			"Set it to the haruspex client's default resource in identity.")
	}
	return s
}

// idpClientTimeout bounds any one exchange with identity made by the default
// client. It is a backstop: every call sets a shorter deadline of its own
// (jwksTimeout, signInCallTimeout, refreshTimeout), and this only decides for
// a call that forgets to. It sits inside the 30-second deadline on /api/v1
// and /mcp requests.
const idpClientTimeout = 20 * time.Second

// errRedirectRefused is what a call to identity fails with when identity
// answers with a redirect. Only reported in logs.
var errRedirectRefused = errors.New("identity answered with a redirect, which is not followed")

// refuseRedirects returns the client to make identity calls with: a copy of
// c (or a new client with idpClientTimeout when c is nil) that never follows
// a redirect.
//
// Go's client follows 307 and 308 by sending the same method and body again
// to wherever Location points, so a redirect from the token endpoint would
// re-post the client secret and the refresh token there. identity has no
// reason to redirect a server-to-server call, so any redirect is a failure:
// the call ends with an error that names no URL, which every caller already
// treats as "identity could not be reached" (never as a verdict on a
// session or a token).
func refuseRedirects(c *http.Client) *http.Client {
	var out http.Client
	if c == nil {
		out.Timeout = idpClientTimeout
	} else {
		out = *c
	}
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return errRedirectRefused }
	return &out
}

// NewFromPool builds the Service the server runs: Postgres-backed, with the
// defaults.
func NewFromPool(cfg config.Config, pool *db.Pool) *Service {
	s := New(Options{Config: cfg, Users: NewPGUserStore(pool)})
	s.refresher.shared = &sharedRefresh{db: pool, call: s.idp.refresh}
	return s
}

// Validator returns the token validator, for a caller that needs to check a
// token outside an HTTP request.
func (s *Service) Validator() *Validator { return s.validator }

// logoutPattern is E54's route. The middleware also reads it: sign-out never
// refreshes the session it is ending. It stays a single string constant so
// the route list (internal/api/routes_list_test.go) can read it.
const logoutPattern = "POST /api/v1/logout"

// Register adds this package's routes to mux:
//
//	GET    /oauth/login            start sign-in
//	GET    /oauth/callback         finish sign-in
//	GET    /api/v1/me              E51
//	POST   /api/v1/impersonation   E52
//	DELETE /api/v1/impersonation   E53
//	POST   /api/v1/session/renew   browser renewal
//	POST   /api/v1/logout          E54
//	GET    /api/v1/config          E55
//
// The /api/v1 handlers rely on Middleware being applied around the mux.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth/login", s.handleLogin)
	mux.HandleFunc("GET /oauth/callback", s.handleCallback)
	mux.HandleFunc("GET /api/v1/me", s.handleMe)
	mux.HandleFunc("POST /api/v1/impersonation", s.handleStartImpersonation)
	mux.HandleFunc("DELETE /api/v1/impersonation", s.handleStopImpersonation)
	mux.HandleFunc(logoutPattern, s.handleLogout)
	mux.HandleFunc("POST /api/v1/session/renew", func(w http.ResponseWriter, r *http.Request) {
		if !refuseBearer(w, r) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("GET /api/v1/config", s.handleConfig)
}

// Wait blocks until the background writes started by requests so far (the
// active-day records) have finished. Call it at shutdown, and in tests
// before asserting on them.
func (s *Service) Wait() { s.background.Wait() }

// baseURL is the app's own public origin: APP_BASE_URL, or failing that the
// request's origin. Behind the cluster's proxy the request's origin is the
// internal one, which is why APP_BASE_URL is set everywhere that matters.
func (s *Service) baseURL(r *http.Request) string {
	if s.cfg.AppBaseURL != "" {
		return s.cfg.AppBaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
