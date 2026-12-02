// Package auth is sign-in and sessions: validating identity's access tokens,
// resolving them to a caller, keeping a session alive by refreshing it,
// impersonation, the OAuth routes, and the session endpoints of the API.
//
// There are no passwords and no server-side session store. A browser session
// IS identity's access token, verbatim, in the httpOnly "token" cookie, with
// the refresh token beside it in "refresh_token". Anything a replica needs to
// serve a request is in the request.
//
// The behaviour is that of the Next.js app (docs/rewrite/inventory/
// platform.md sections 2 to 5), reproduced on purpose, quirks included.
// docs/rewrite/notes/auth.md lists the quirks kept and the few places this
// package is stricter.
//
// Nothing here logs a token, a cookie value or a secret, or puts one in an
// error.
package auth

import (
	"crypto/rand"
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
	// HTTPClient makes every call to identity. Nil means a client with no
	// overall timeout; each call sets its own deadline.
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
	client := o.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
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

// NewFromPool builds the Service the server runs: Postgres-backed, with the
// defaults.
func NewFromPool(cfg config.Config, pool *db.Pool) *Service {
	return New(Options{Config: cfg, Users: NewPGUserStore(pool)})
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
