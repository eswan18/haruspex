package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/eswan18/haruspex/api/internal/config"
)

// release identifies the build to Sentry. It is set at build time:
//
//	go build -ldflags "-X main.release=$SHORT_SHA" ./cmd/haruspex
//
// and left empty otherwise, in which case events carry no release.
var release string

// sentryFlushTimeout bounds how long shutdown waits for queued events.
const sentryFlushTimeout = 2 * time.Second

// initSentry turns server-side error reporting on when SENTRY_DSN is set
// (and SENTRY_ENABLED is not "false", as before). With no DSN it does
// nothing at all: no client, no network. The returned function flushes
// queued events and is safe to call either way.
//
// Only panics are reported (see reportPanics). No traces are sent: nothing
// in this binary starts a span, so SENTRY_TRACES_SAMPLE_RATE has no effect
// on the server yet.
func initSentry(cfg config.Config) (flush func(), err error) {
	noop := func() {}
	if cfg.SentryDSN == "" || !cfg.SentryEnabled {
		return noop, nil
	}
	err = sentry.Init(sentry.ClientOptions{
		Dsn:         cfg.SentryDSN,
		Environment: sentryEnvironment(cfg.AppBaseURL),
		Release:     release,
	})
	if err != nil {
		return noop, fmt.Errorf("initialising Sentry: %w", err)
	}
	return func() { sentry.Flush(sentryFlushTimeout) }, nil
}

// sentryEnvironment says which Sentry environment events belong to, judged
// from where the app is served (APP_BASE_URL). Ported from
// lib/sentry-utils.ts, which the browser also runs against its own hostname,
// so the two always agree.
//
// Staging and production run the same image and report to the same DSN;
// without this every event would be filed under "production". An address
// this does not recognise counts as production, so a new production hostname
// is never filed somewhere no alert is looking.
func sentryEnvironment(urlOrHost string) string {
	if urlOrHost == "" {
		return "local"
	}
	raw := urlOrHost
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "local"
	}
	// Hostname drops the brackets of an IPv6 literal; the original compared
	// against "[::1]".
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return "local"
	}
	if hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1" || strings.HasSuffix(hostname, ".localhost") {
		return "local"
	}
	labels := strings.Split(hostname, ".")
	for _, label := range labels {
		if label == "preview" {
			return "preview"
		}
	}
	for _, label := range labels {
		if label == "staging" || strings.HasSuffix(label, "-staging") {
			return "staging"
		}
	}
	return "production"
}

// reportPanics sends a handler's panic to Sentry and then lets it continue,
// so httpx.Recover (which must wrap this) still logs it and writes the 500.
// httpx.Recover offers no hook to report from, which is why this is a
// separate middleware. It does nothing when Sentry was not initialised.
func reportPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			// http.ErrAbortHandler is how a handler deliberately aborts a
			// response; it is not a fault.
			if rec != http.ErrAbortHandler && sentry.CurrentHub().Client() != nil {
				hub := sentry.CurrentHub().Clone()
				// The request is attached without its body, cookies or
				// Authorization header: those are credentials.
				hub.Scope().SetRequest(sanitised(r))
				hub.RecoverWithContext(r.Context(), rec)
			}
			panic(rec)
		}()
		next.ServeHTTP(w, r)
	})
}

// reportedHeaders are the only request headers that go to Sentry. An
// allow-list, not a list of things to remove: Cookie and Authorization are
// credentials, Referer carries the previous page's query string (an
// unsubscribe token, an OAuth code), and the next header someone adds
// should have to be argued in, not remembered out.
var reportedHeaders = []string{"Accept", "Content-Type", "User-Agent"}

// sanitised is r with nothing secret left on it: no body, no query string
// (unsubscribe links and OAuth codes travel there), no fragment, and only
// the headers in reportedHeaders.
func sanitised(r *http.Request) *http.Request {
	clean := r.Clone(r.Context())
	clean.Body = http.NoBody
	clean.Header = http.Header{}
	for _, name := range reportedHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			clean.Header[name] = append([]string(nil), values...)
		}
	}
	if clean.URL != nil {
		u := *clean.URL
		u.RawQuery = ""
		u.Fragment = ""
		u.User = nil
		clean.URL = &u
	}
	clean.RequestURI = ""
	return clean
}
