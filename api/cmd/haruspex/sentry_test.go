package main

import (
	"fmt"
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
	// The page the request came from: its address carries the same secrets.
	r.Header.Set("Referer", "https://haruspex.fyi/unsubscribe?t=secret-token")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("X-Anything-New", "secret-token")
	r.Header.Set("User-Agent", "test-agent")
	r.Header.Set("Content-Type", "application/json")
	clean := sanitised(r)

	if clean.URL.RawQuery != "" || clean.Body != http.NoBody || clean.RequestURI != "" {
		t.Errorf("not clean: query %q, uri %q", clean.URL.RawQuery, clean.RequestURI)
	}
	// Only the allow-listed headers survive, whatever else arrives.
	for name := range clean.Header {
		if name != "Accept" && name != "Content-Type" && name != "User-Agent" {
			t.Errorf("header %s was passed on", name)
		}
	}
	if clean.Header.Get("User-Agent") != "test-agent" || clean.Header.Get("Content-Type") != "application/json" {
		t.Errorf("allowed headers were dropped: %v", clean.Header)
	}
	if strings.Contains(fmt.Sprintf("%v %v", clean.Header, clean.URL), "secret-token") {
		t.Errorf("a secret survived: %v %v", clean.Header, clean.URL)
	}
	if r.Header.Get("Cookie") == "" || r.URL.RawQuery == "" || r.Header.Get("Referer") == "" {
		t.Error("the original request was changed")
	}
}
