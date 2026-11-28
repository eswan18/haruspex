package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func TestStatusFor(t *testing.T) {
	cases := []struct {
		code      ops.Code
		hasCaller bool
		want      int
	}{
		{ops.CodeValidation, false, 400},
		{ops.CodeValidation, true, 400},
		{ops.CodeNotFound, false, 404},
		{ops.CodeNotFound, true, 404},
		{ops.CodeUnauthorized, false, 401},
		{ops.CodeUnauthorized, true, 403},
		{ops.CodeDatabase, false, 500},
		{ops.CodeDatabase, true, 500},
		{ops.CodeUnknown, false, 500},
		{ops.CodeUnknown, true, 500},
		{ops.Code("SOMETHING_ELSE"), true, 500},
	}
	for _, c := range cases {
		if got := StatusFor(c.code, c.hasCaller); got != c.want {
			t.Errorf("StatusFor(%s, caller=%v) = %d, want %d", c.code, c.hasCaller, got, c.want)
		}
	}
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) envelopeError {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not the envelope: %v: %s", err, rec.Body.String())
	}
	return env.Error
}

func TestWriteErrorEnvelopeAndCallerDependentStatus(t *testing.T) {
	signedIn := &ops.Caller{User: ops.User{ID: 7}}
	cases := []struct {
		name       string
		caller     *ops.Caller
		err        error
		wantStatus int
		wantBody   string
	}{
		{"anonymous refusal", nil, ops.Unauthorized("You must be logged in to create a prop"), 401,
			`{"error":{"code":"UNAUTHORIZED","message":"You must be logged in to create a prop"}}`},
		{"signed-in refusal", signedIn, ops.Unauthorized("Only admins can create competitions"), 403,
			`{"error":{"code":"UNAUTHORIZED","message":"Only admins can create competitions"}}`},
		{"validation with fields", signedIn, ops.ValidationFields("Invalid", map[string][]string{"name": {"Required"}}), 400,
			`{"error":{"code":"VALIDATION_ERROR","message":"Invalid","fields":{"name":["Required"]}}}`},
		{"wrapped ops error", nil, fmt.Errorf("handler: %w", ops.NotFound("Prop not found")), 404,
			`{"error":{"code":"NOT_FOUND","message":"Prop not found"}}`},
		{"database error hides its cause", signedIn, ops.Database("Failed to create prop").WithCause(errors.New("duplicate key secret@example.com")), 500,
			`{"error":{"code":"DATABASE_ERROR","message":"Failed to create prop"}}`},
		{"plain error hides everything", signedIn, errors.New("pq: password is hunter2"), 500,
			`{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/api/v1/props", nil)
			if c.caller != nil {
				req = req.WithContext(WithCaller(req.Context(), c.caller))
			}
			WriteError(rec, req, c.err)
			if rec.Code != c.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, c.wantStatus)
			}
			decodeEnvelope(t, rec)
			if got := strings.TrimSpace(rec.Body.String()); got != c.wantBody {
				t.Errorf("body = %s\nwant   %s", got, c.wantBody)
			}
		})
	}
}

func TestDecodeJSON(t *testing.T) {
	type input struct {
		Name string `json:"name"`
	}
	cases := []struct {
		name    string
		body    string
		wantErr string // "" for success
	}{
		{"ok", `{"name":"a"}`, ""},
		{"unknown field", `{"name":"a","nmae":"b"}`, msgBodyInvalid},
		{"malformed", `{"name":`, msgBodyInvalid},
		{"empty", ``, msgBodyInvalid},
		{"wrong type", `{"name":3}`, msgBodyInvalid},
		{"trailing value", `{"name":"a"}{"name":"b"}`, msgBodyInvalid},
		{"trailing garbage", `{"name":"a"} x`, msgBodyInvalid},
		{"too large", `{"name":"` + strings.Repeat("a", MaxBodyBytes) + `"}`, msgBodyTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var in input
			rec := httptest.NewRecorder()
			err := DecodeJSON(rec, httptest.NewRequest("POST", "/", strings.NewReader(c.body)), &in)
			if c.wantErr == "" {
				if err != nil || in.Name != "a" {
					t.Fatalf("err = %v, in = %+v", err, in)
				}
				return
			}
			var opErr *ops.Error
			if !errors.As(err, &opErr) || opErr.Code != ops.CodeValidation || opErr.Message != c.wantErr {
				t.Fatalf("err = %v, want VALIDATION_ERROR %q", err, c.wantErr)
			}
		})
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 201, map[string]int{"id": 3})
	if rec.Code != 201 || strings.TrimSpace(rec.Body.String()) != `{"id":3}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}

	rec = httptest.NewRecorder()
	WriteJSON(rec, 204, nil)
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("204 should have no body: %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	WriteJSON(rec, 200, make(chan int)) // cannot be encoded
	if rec.Code != 500 || decodeEnvelope(t, rec).Code != ops.CodeUnknown {
		t.Errorf("unencodable value: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCrossSiteCheck(t *testing.T) {
	const origin = "https://haruspex.fyi"
	type h = map[string]string
	json := "application/json"
	cases := []struct {
		name    string
		allowed string
		method  string
		headers h
		want    int // 0 = allowed
	}{
		{"GET needs nothing", origin, "GET", h{}, 0},
		{"HEAD needs nothing", origin, "HEAD", h{}, 0},
		{"GET from another site is still allowed", origin, "GET", h{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 0},
		{"browser POST, both headers", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "same-origin", "Origin": origin}, 0},
		{"POST with only Sec-Fetch-Site", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "same-origin"}, 0},
		{"POST with only Origin", origin, "POST", h{"Content-Type": json, "Origin": origin}, 0},
		{"charset parameter is fine", origin, "POST", h{"Content-Type": "application/json; charset=utf-8", "Origin": origin}, 0},
		{"origin host compares case-insensitively", origin, "PUT", h{"Content-Type": json, "Origin": "https://HARUSPEX.fyi"}, 0},
		{"DELETE is checked too", origin, "DELETE", h{"Content-Type": json}, 403},
		{"PATCH with neither header", origin, "PATCH", h{"Content-Type": json}, 403},
		{"OPTIONS is not exempt", origin, "OPTIONS", h{"Origin": "https://evil.example"}, 415},
		{"no content type", origin, "POST", h{"Sec-Fetch-Site": "same-origin", "Origin": origin}, 415},
		{"form post", origin, "POST", h{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "same-origin"}, 415},
		{"text/plain json smuggling", origin, "POST", h{"Content-Type": "text/plain", "Origin": origin}, 415},
		{"cross-site", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403},
		{"same-site subdomain is not same-origin", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "same-site", "Origin": "https://staging.haruspex.fyi"}, 403},
		{"Sec-Fetch-Site none", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "none"}, 403},
		{"foreign Origin alone", origin, "POST", h{"Content-Type": json, "Origin": "https://evil.example"}, 403},
		{"headers disagree: forged fetch-site", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "same-origin", "Origin": "https://evil.example"}, 403},
		{"headers disagree: forged origin", origin, "POST", h{"Content-Type": json, "Sec-Fetch-Site": "cross-site", "Origin": origin}, 403},
		{"wrong scheme", origin, "POST", h{"Content-Type": json, "Origin": "http://haruspex.fyi"}, 403},
		{"wrong port", origin, "POST", h{"Content-Type": json, "Origin": "https://haruspex.fyi:8443"}, 403},
		{"null origin", origin, "POST", h{"Content-Type": json, "Origin": "null"}, 403},
		{"lookalike suffix", origin, "POST", h{"Content-Type": json, "Origin": "https://haruspex.fyi.evil.example"}, 403},
		{"no APP_BASE_URL: origin matches Host", "", "POST", h{"Content-Type": json, "Origin": "http://localhost:3000"}, 0},
		{"no APP_BASE_URL: origin differs from Host", "", "POST", h{"Content-Type": json, "Origin": "http://localhost:4000"}, 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reached := false
			handler := CrossSite{AllowedOrigin: c.allowed}.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
			}))
			req := httptest.NewRequest(c.method, "http://localhost:3000/api/v1/props", nil)
			for k, v := range c.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if c.want == 0 {
				if !reached || rec.Code != 200 {
					t.Fatalf("refused with %d: %s", rec.Code, rec.Body.String())
				}
				return
			}
			if reached {
				t.Fatal("request reached the handler")
			}
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
			wantCode := ops.CodeUnauthorized
			if c.want == 415 {
				wantCode = ops.CodeValidation
			}
			if got := decodeEnvelope(t, rec).Code; got != wantCode {
				t.Errorf("code = %s, want %s", got, wantCode)
			}
		})
	}
}

func TestCrossSiteExempt(t *testing.T) {
	check := CrossSite{AllowedOrigin: "https://haruspex.fyi", Exempt: func(r *http.Request) bool {
		return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	}}
	req := httptest.NewRequest("POST", "/api/v1/props", nil)
	if check.Check(req) == nil {
		t.Fatal("a request without the exemption must still be refused")
	}
	req.Header.Set("Authorization", "Bearer abc")
	if refusal := check.Check(req); refusal != nil {
		t.Fatalf("exempt request refused: %v", refusal)
	}
}

func TestRequestID(t *testing.T) {
	var seen string
	handler := WithRequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = RequestID(r.Context()) }))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(seen) || rec.Header().Get(RequestIDHeader) != seen {
		t.Errorf("generated id = %q, header = %q", seen, rec.Header().Get(RequestIDHeader))
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(RequestIDHeader, "abc-123_x.y")
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if seen != "abc-123_x.y" {
		t.Errorf("a plain inbound id should be kept, got %q", seen)
	}

	for _, bad := range []string{"has space", "new\nline", strings.Repeat("a", 65), `"quoted"`} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set(RequestIDHeader, bad)
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if seen == bad {
			t.Errorf("unsafe inbound id %q was kept", bad)
		}
	}
}

// captureLogs points slog's default logger at a buffer for one test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(NewLogHandler(&buf, &buf, slog.LevelDebug)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

func TestRecover(t *testing.T) {
	logs := captureLogs(t)
	handler := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("boom: secret detail") }))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/x", nil))

	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	if env := decodeEnvelope(t, rec); env.Code != ops.CodeUnknown || env.Message != "Something went wrong" {
		t.Errorf("envelope = %+v", env)
	}
	if strings.Contains(rec.Body.String(), "secret detail") {
		t.Error("panic value leaked to the client")
	}
	if !strings.Contains(logs.String(), "Panic in request handler") || !strings.Contains(logs.String(), "boom: secret detail") {
		t.Errorf("panic not logged: %s", logs.String())
	}

	// A response already under way is left alone.
	handler = Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		panic("late")
	}))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 202 || rec.Body.Len() != 0 {
		t.Errorf("started response was overwritten: %d %q", rec.Code, rec.Body.String())
	}
}

func TestLogRequests(t *testing.T) {
	logs := captureLogs(t)
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What the authentication middleware will do.
		r = r.WithContext(WithCaller(r.Context(), &ops.Caller{User: ops.User{ID: 42}}))
		if r.URL.Path == "/api/v1/fail" {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	handler := Chain(inner, WithRequestID, LogRequests)

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/props?token=sekrit", nil))
	line := logs.String()
	pattern := `^\[\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z\] INFO: HTTP request \| \{.*\}\n$`
	if !regexp.MustCompile(pattern).MatchString(line) {
		t.Fatalf("line does not match the old logger's format: %q", line)
	}
	var context map[string]any
	if err := json.Unmarshal([]byte(line[strings.Index(line, "| ")+2:]), &context); err != nil {
		t.Fatalf("context is not JSON: %v", err)
	}
	if context["method"] != "POST" || context["path"] != "/api/v1/props" || context["status"] != float64(200) || context["userId"] != float64(42) {
		t.Errorf("context = %v", context)
	}
	if _, ok := context["duration"].(float64); !ok || context["requestId"] == "" {
		t.Errorf("context lacks duration or requestId: %v", context)
	}
	if strings.Contains(line, "sekrit") {
		t.Error("the query string must not be logged")
	}

	logs.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/fail", nil))
	if !strings.Contains(logs.String(), "] ERROR: HTTP request") {
		t.Errorf("a 500 should log at error: %q", logs.String())
	}

	logs.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/health", nil))
	if !strings.Contains(logs.String(), "] DEBUG: HTTP request") {
		t.Errorf("health checks should log at debug: %q", logs.String())
	}
}

func TestLogHandlerFormat(t *testing.T) {
	var out, errOut bytes.Buffer
	logger := slog.New(NewLogHandler(&out, &errOut, slog.LevelInfo))

	logger.Debug("hidden")
	logger.Info("Successful IDP login")
	logger.Info("Database operation: createProp", "operation", "createProp", "table", "props", "userId", 7)
	logger.Warn("Token refresh failed; keeping the session", "operation", "proxy.refreshAccessToken")
	logger.Error("Database operation failed: createProp", "error", errors.New("boom"))
	logger.With("requestId", "r1").WithGroup("db").Info("grouped", "table", "props")

	outLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	errLines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
	if len(outLines) != 3 || len(errLines) != 2 {
		t.Fatalf("want 3 lines on out and 2 on errOut, got %d and %d:\n%s\n%s", len(outLines), len(errLines), out.String(), errOut.String())
	}
	ts := `\[\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z\] `
	want := []struct{ line, pattern string }{
		{outLines[0], ts + `INFO: Successful IDP login$`},
		{outLines[1], ts + `INFO: Database operation: createProp \| \{"operation":"createProp","table":"props","userId":7\}$`},
		{outLines[2], ts + `INFO: grouped \| \{"db":\{"table":"props"\},"requestId":"r1"\}$`},
		{errLines[0], ts + `WARN: Token refresh failed; keeping the session \| \{"operation":"proxy.refreshAccessToken"\}$`},
		{errLines[1], ts + `ERROR: Database operation failed: createProp \| \{"error":\{"message":"boom","name":"\*errors.errorString"\}\}$`},
	}
	for _, w := range want {
		if !regexp.MustCompile("^" + w.pattern).MatchString(w.line) {
			t.Errorf("line %q does not match %s", w.line, w.pattern)
		}
	}
}

func TestNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	NotFound(rec, httptest.NewRequest("GET", "/api/v1/nope", nil))
	if rec.Code != 404 || strings.TrimSpace(rec.Body.String()) != `{"error":{"code":"NOT_FOUND","message":"Not found"}}` {
		t.Errorf("got %d %s", rec.Code, rec.Body.String())
	}
}
