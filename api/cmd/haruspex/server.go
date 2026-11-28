package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/web"
)

// apiPrefix is the JSON API. The cross-site check guards exactly this.
const apiPrefix = "/api/v1/"

// newHandler builds the whole HTTP surface: the registered routes, the
// frontend behind them, and the middleware around both.
func newHandler(d Deps, frontend *web.Handler) http.Handler {
	mux := http.NewServeMux()
	Routes(mux, d)
	mux.Handle("/", frontend)

	crossSite := httpx.CrossSite{AllowedOrigin: d.Config.AppBaseURL}
	guarded := crossSite.Middleware(mux)
	routed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Applied here, by path, so no route under /api/v1/ can be
		// registered without it. /api/unsubscribe (a mail client's
		// one-click POST) and /mcp are deliberately outside.
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			guarded.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})

	return httpx.Chain(routed, httpx.WithRequestID, httpx.LogRequests, httpx.Recover)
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
