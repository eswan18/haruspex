package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
)

// The vectors of lib/sentry-utils.test.ts.
func TestSentryEnvironment(t *testing.T) {
	cases := []struct{ address, want string }{
		{"https://haruspex.fyi", "production"},
		{"haruspex.fyi", "production"},
		{"https://staging.haruspex.fyi", "staging"},
		{"staging.haruspex.fyi", "staging"},
		{"https://haruspex-staging.tailc06f30.ts.net", "staging"},
		{"https://haruspex.my-branch.preview.footstrike.run", "preview"},
		{"http://localhost:3000", "local"},
		{"localhost", "local"},
		{"http://127.0.0.1:3100", "local"},
		{"http://[::1]:3000", "local"},
		{"http://app.localhost:3000", "local"},
		// is local when the address is unknown or unreadable
		{"", "local"},
		{"http://", "local"},
		// counts a hostname it does not recognise as production
		{"https://forecasts.example.com", "production"},
		// "staging" has to be a whole label, or end one after a hyphen
		{"https://upstaging.example.com", "production"},
		// ignores case
		{"https://STAGING.Haruspex.fyi", "staging"},
	}
	for _, c := range cases {
		if got := sentryEnvironment(c.address); got != c.want {
			t.Errorf("sentryEnvironment(%q) = %q, want %q", c.address, got, c.want)
		}
	}
}

func TestInitSentryDoesNothingWithoutADSN(t *testing.T) {
	for name, cfg := range map[string]config.Config{
		"no DSN":   {SentryEnabled: true},
		"disabled": {SentryDSN: "https://key@sentry.invalid/1", SentryEnabled: false},
	} {
		flush, err := initSentry(cfg)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		flush() // must be callable
	}
}

// With or without Sentry, a panic still reaches httpx.Recover and becomes
// the usual 500 envelope.
func TestReportPanicsLetsThePanicThrough(t *testing.T) {
	boom := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()
	httpx.Chain(boom, httpx.Recover, reportPanics).ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/x?t=secret", nil))
	if rec.Code != 500 || strings.TrimSpace(rec.Body.String()) != `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}` {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestSanitisedRequestCarriesNoCredentials(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/x?t=secret-token", strings.NewReader(`{"a":1}`))
	r.Header.Set("Cookie", "token=abc")
	r.Header.Set("Authorization", "Bearer abc")
	clean := sanitised(r)
	if clean.Header.Get("Cookie") != "" || clean.Header.Get("Authorization") != "" || clean.URL.RawQuery != "" || clean.Body != http.NoBody {
		t.Errorf("not clean: %v %q", clean.Header, clean.URL.RawQuery)
	}
	if r.Header.Get("Cookie") == "" || r.URL.RawQuery == "" {
		t.Error("the original request was changed")
	}
}
