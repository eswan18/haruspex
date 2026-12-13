package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/web"
)

// nonPagePolicy is the content security policy of every response the
// frontend handler does not write.
const nonPagePolicy = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// strictTransport tells a browser to use https for this host, and this host
// only, for the next year. It says nothing about subdomains and does not ask
// for a place on the preload list: staging and any future subdomain are
// decisions of their own, and preloading is close to irreversible.
const strictTransport = "max-age=31536000"

// setSecurityHeaders puts on h what every response from this origin carries,
// before anything else has had a chance to write one.
func setSecurityHeaders(h http.Header, production bool) {
	// The policy of everything that is not a page: an API, MCP, health or
	// error response opened directly in a browser may load and run nothing.
	// The frontend handler replaces it with the page's own (web.WithPolicy).
	h.Set("Content-Security-Policy", nonPagePolicy)
	// A browser must take each body as the type it is declared to be.
	h.Set("X-Content-Type-Options", "nosniff")
	// No other site is told what page a reader came from: the address of an
	// unsubscribe page holds a token, and a private competition's address is
	// nobody else's business. "no-referrer" would hide nothing more from
	// them, and makes a browser send "Origin: null" with a form posted to
	// this site itself, which a same-origin check has to refuse.
	h.Set("Referrer-Policy", "same-origin")
	// Only where the site is served over https, which NODE_ENV=production
	// stands for, as it does for Secure cookies. TLS ends before the pod, so
	// the request itself cannot say. On staging ingress-nginx sends a value
	// of its own, which replaces this one.
	if production {
		h.Set("Strict-Transport-Security", strictTransport)
	}
}

// apiPrefix is the JSON API. The cross-site check guards exactly this.
const apiPrefix = "/api/v1/"

// mcpPath is the MCP server's one endpoint.
const mcpPath = "/mcp"

// requestTimeout is the deadline of every request to the JSON API and to
// /mcp (httpx.WithDeadline). It bounds what a request holds, database
// connections above all: with ten in the pool, ten requests stuck on a slow
// or blocked query used to make every other request wait without limit.
// Inside a transaction the database's own limits (db.DefaultLimits, 15 s a
// statement) fire first and say why; the deadline is what ends the queries
// on the bare pool and a wait for a free connection. It is 30 s because the
// slowest legitimate requests are a session renewal that waits on identity
// (bounded at 20 s by the refresh itself) and an announcement, which
// publishes one event per reader, eight at a time, each normally answered in
// well under a second. If Pub/Sub were slow enough for an announcement not
// to fit, the publishes left at the deadline fail and are counted as failed
// in its result, as they already were when the admin's browser went away.
//
// /mcp gets it too: it is served stateless, so every request is one POST
// whose reply (JSON, or an event stream for older clients) ends when its
// tool calls do, and there is no long-lived stream to cut (GET answers 405).
//
// Sign-in (/oauth/) does not: its callback makes two identity calls of up to
// 15 s each, and its one database write is a single-row upsert. Nor do the
// frontend's files, which touch no database and may be slow to download.
const requestTimeout = 30 * time.Second

// newHandler builds the whole HTTP surface: the registered routes, the
// frontend behind them, and the middleware around both.
func newHandler(d Deps, frontend *web.Handler) http.Handler {
	d.fill()
	mux := http.NewServeMux()
	Routes(mux, d)
	return assemble(mux, d, frontend)
}

// assemble wraps an already-populated mux. It is split from newHandler so a
// test can register its own routes and still go through the real wiring.
func assemble(mux *http.ServeMux, d Deps, frontend http.Handler) http.Handler {
	routed := router{mux: mux, frontend: frontend}

	// A request with an Authorization header has its cookies ignored by the
	// session middleware, so it cannot be a forged cross-site request and
	// is let off the same-origin half of the check (not the content type).
	// Both sides use the one test, auth.HasAuthorization.
	crossSite := httpx.CrossSite{AllowedOrigin: d.Config.AppBaseURL, Exempt: auth.HasAuthorization}
	// The deadline is outermost so it also bounds the session middleware's
	// own database reads.
	deadline := httpx.WithDeadline(requestTimeout)
	guarded := deadline(crossSite.Middleware(d.Auth.Middleware(routed)))
	mcp := deadline(routed)
	top := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header(), d.Config.Production())
		// Applied here, by path, so no route under /api/v1/ can be
		// registered without it. /api/unsubscribe (a mail client's
		// one-click POST) and /mcp are deliberately outside.
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			guarded.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == mcpPath {
			mcp.ServeHTTP(w, r)
			return
		}
		routed.ServeHTTP(w, r)
	})

	// reportPanics is innermost so it sees the panic first, reports it and
	// lets it carry on to httpx.Recover, which writes the response.
	return httpx.Chain(top, httpx.WithRequestID, httpx.LogRequests, httpx.Recover, reportPanics)
}

// router sends a request to the mux when a route matches, and otherwise
// decides what the unmatched request gets. The standard mux answers an
// unknown path or a wrong method in plain text; under the server's own
// prefixes (web.IsAPIPath) the contract wants the JSON envelope instead, and
// everywhere else an unknown path is the frontend's (its router shows the
// not-found page).
//
// The frontend is deliberately not mounted on "/" in the mux: a catch-all
// would match every method on every path, so a known path with the wrong
// method would never be a 405. Asking the mux first which handler it would
// use, and only then answering, leaves a route's own 404s and 405s alone,
// since those are written by the handler after the mux matched it.
type router struct {
	mux      *http.ServeMux
	frontend http.Handler
}

func (rt router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	handler, pattern := rt.mux.Handler(r)
	if pattern != "" {
		rt.mux.ServeHTTP(w, r) // not handler.ServeHTTP: ServeHTTP also sets the path values
		return
	}

	// No pattern: the mux has a canned answer (404, 405, or a redirect that
	// cleans the path). Run it against a probe to learn which.
	probe := &probeWriter{header: http.Header{}}
	handler.ServeHTTP(probe, r)
	switch probe.status {
	case http.StatusMethodNotAllowed:
		if web.IsAPIPath(r.URL.Path) {
			httpx.MethodNotAllowed(w, probe.header.Get("Allow"))
			return
		}
	case http.StatusNotFound:
		if web.IsAPIPath(r.URL.Path) {
			httpx.NotFound(w, r)
			return
		}
		rt.frontend.ServeHTTP(w, r)
		return
	}
	// A redirect, or a 405 outside the API prefixes: the mux's own answer.
	handler.ServeHTTP(w, r)
}

// probeWriter records the status and headers of a handler's answer and
// drops the body.
type probeWriter struct {
	header http.Header
	status int
}

func (p *probeWriter) Header() http.Header         { return p.header }
func (p *probeWriter) Write(b []byte) (int, error) { return len(b), nil }
func (p *probeWriter) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

// registerHealth serves GET and OPTIONS /api/health exactly as the old
// route did: 200, {"status":"ok","timestamp":<ISO-8601 UTC, milliseconds>},
// permissive CORS, and no database or IdP call. The probes, the uptime check
// and the e2e readiness loop depend on it answering whenever the process is
// up.
func registerHealth(mux *http.ServeMux) {
	cors := func(w http.ResponseWriter) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "*")
	}
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		cors(w)
		httpx.WriteJSON(w, http.StatusOK, healthBody{
			Status:    "ok",
			Timestamp: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	})
	mux.HandleFunc("OPTIONS /api/health", func(w http.ResponseWriter, r *http.Request) {
		cors(w)
		w.WriteHeader(http.StatusOK)
	})
}

// healthBody's field order is the old response's.
type healthBody struct {
	Status    string `json:"status"`
	Timestamp string `json:"timestamp"`
}
