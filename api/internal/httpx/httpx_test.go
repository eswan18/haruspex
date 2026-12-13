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
		{"unknown members are ignored", `{"name":"a","nmae":"b","extra":{"x":[1]}}`, ""},
		{"duplicate member", `{"name":"b","name":"a"}`, msgBodyInvalid},
		{"member matching only ignoring case", `{"Name":"a"}`, msgBodyInvalid},
		{"leading white space", " \n\t{\"name\":\"a\"}\n", ""},
		{"malformed", `{"name":`, msgBodyInvalid},
		{"null is not an object", `null`, msgBodyInvalid},
		{"array is not an object", `[{"name":"a"}]`, msgBodyInvalid},
		{"string is not an object", `"a"`, msgBodyInvalid},
		{"number is not an object", `3`, msgBodyInvalid},
		{"empty", ``, msgBodyInvalid},
		{"wrong type", `{"name":3}`, msgBodyInvalid},
		{"trailing value", `{"name":"a"}{"name":"b"}`, msgBodyInvalid},
		{"trailing garbage", `{"name":"a"} x`, msgBodyInvalid},
		{"too large", `{"name":"` + strings.Repeat("a", MaxBodyBytes) + `"}`, msgBodyTooLarge},
	}
	if msgBodyInvalid != "Invalid request body" {
		t.Fatalf("the generic message is the contract's (API.md 1.4): %q", msgBodyInvalid)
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

func TestDecodeJSONMembers(t *testing.T) {
	type input struct {
		Name  *string `json:"name"`
		Email *string `json:"email"`
	}
	cases := []struct {
		name string
		body string
		want Members
	}{
		{"empty object", `{}`, Members{}},
		{"document order, not struct order", `{"email":"e","name":"n"}`, Members{"email", "name"}},
		{"null is present", `{"name":null}`, Members{"name"}},
		{"unknown members are named too", `{"zzz":{"a":1,"b":[{"c":2}]},"name":"n","aaa":1}`, Members{"zzz", "name", "aaa"}},
		{"nested names are not top level", `{"x":{"name":"n"}}`, Members{"x"}},
		{"escaped name is decoded", `{"na\u006de":"n"}`, Members{"name"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var in input
			got, err := DecodeJSONMembers(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(c.body)), &in)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, "|") != strings.Join(c.want, "|") || len(got) != len(c.want) {
				t.Errorf("members = %v, want %v", got, c.want)
			}
		})
	}

	t.Run("Has tells absent from null", func(t *testing.T) {
		var in input
		got, err := DecodeJSONMembers(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"name":null}`)), &in)
		if err != nil || !got.Has("name") || got.Has("email") || in.Name != nil {
			t.Errorf("members %v, err %v, in %+v", got, err, in)
		}
	})

	for _, body := range []string{``, `null`, `[]`, `{"name":3}`, `{"name":"a"} {}`, `{"name":"a"`, `{"a":1,"b":2,"a":3}`} {
		_, err := DecodeJSONMembers(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &input{})
		var opErr *ops.Error
		if !errors.As(err, &opErr) || opErr.Code != ops.CodeValidation || opErr.Message != "Invalid request body" {
			t.Errorf("body %q: err = %v", body, err)
		}
	}
}

// The member names of a body are held to one reading: nothing an exact-name
// reader sees can differ from what encoding/json stores.
func TestDecodeJSONBodyMemberNames(t *testing.T) {
	type item struct {
		ID   int64  `json:"id"`
		Text string `json:"text"`
	}
	type base struct {
		Owner string `json:"owner"`
	}
	type input struct {
		base
		Name     ops.Optional[string] `json:"name,omitempty"`
		Status   string               `json:"status,omitempty"`
		Kelvin   string               `json:"k,omitempty"`
		Items    []item               `json:"items,omitempty"`
		One      *item                `json:"one,omitempty"`
		Wrapped  ops.Optional[[]item] `json:"wrapped,omitempty"`
		Grid     [][]item             `json:"grid,omitempty"`
		Labels   map[string]item      `json:"labels,omitempty"`
		Skipped  string               `json:"-"`
		GoName   string
		internal string
	}
	ok := []struct{ name, body string }{
		{"exact names", `{"owner":"o","name":"n","status":"s","items":[{"id":1,"text":"a"}],"one":{"id":2,"text":"b"}}`},
		{"unknown members, any case, once each", `{"Extra":1,"other":{"A":1,"a":2}}`},
		{"a map's keys differ only in case: they are data", `{"labels":{"a":{"id":1},"A":{"id":2}}}`},
		{"a field with no json tag, by its Go name", `{"GoName":"x"}`},
		{"a json:\"-\" field and an unexported one are unknown members", `{"Skipped":1,"Internal":2}`},
		{"null and empty containers", `{"items":null,"one":null,"wrapped":null,"grid":[[]],"labels":{}}`},
	}
	for _, c := range ok {
		t.Run(c.name, func(t *testing.T) {
			var in input
			if _, _, err := DecodeJSONBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(c.body)), &in); err != nil {
				t.Fatalf("%s: %v", c.body, err)
			}
		})
	}

	refused := []struct{ name, body string }{
		{"two names equal ignoring case", `{"name":"v","NAME":null}`},
		{"the same name twice", `{"name":"v","name":null}`},
		{"the same unknown name twice", `{"extra":1,"extra":2}`},
		{"unknown names equal ignoring case", `{"extra":1,"EXTRA":2}`},
		{"a field matched only ignoring case", `{"Name":"v"}`},
		{"a promoted field matched only ignoring case", `{"OWNER":"o"}`},
		{"a Go-named field matched only ignoring case", `{"goname":"x"}`},
		{"the long s folds with s, as encoding/json folds it", "{\"ſtatus\":\"x\"}"},
		{"the Kelvin sign folds with k", "{\"K\":\"x\"}"},
		{"an escaped name is compared decoded", `{"name":"v","NAME":null}`},
		{"inside an array of objects", `{"items":[{"id":1,"text":"a"},{"id":2,"text":"b","TEXT":"c"}]}`},
		{"a field matched only ignoring case inside an array", `{"items":[{"ID":1}]}`},
		{"inside a pointer to an object", `{"one":{"id":1,"id":2}}`},
		{"inside an Optional of an array of objects", `{"wrapped":[{"Text":"a"}]}`},
		{"inside an array of arrays", `{"grid":[[{"id":1}],[{"Id":2}]]}`},
		{"a map's key repeated exactly", `{"labels":{"a":{"id":1},"a":{"id":2}}}`},
		{"inside a map's value", `{"labels":{"a":{"id":1,"ID":2}}}`},
		{"a json:\"-\" field is unknown, so only repeats count", `{"Skipped":1,"skipped":2}`},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			var in input
			_, _, err := DecodeJSONBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(c.body)), &in)
			var opErr *ops.Error
			if !errors.As(err, &opErr) || opErr.Code != ops.CodeValidation || opErr.Message != msgBodyInvalid {
				t.Fatalf("%s: err = %v, want VALIDATION_ERROR %q", c.body, err, msgBodyInvalid)
			}
		})
	}

	t.Run("encoding/json does read these the way the check assumes", func(t *testing.T) {
		// If a future encoding/json stopped matching case-insensitively (or
		// folded differently), the rule above would need revisiting; this
		// pins the behaviour it guards against.
		var in input
		if err := json.Unmarshal([]byte("{\"ſtatus\":\"x\",\"K\":\"y\",\"NAME\":null,\"Owner\":\"o\"}"), &in); err != nil {
			t.Fatal(err)
		}
		if in.Status != "x" || in.Kelvin != "y" || !in.Name.Null || in.Owner != "o" {
			t.Errorf("in = %+v", in)
		}
	})

	t.Run("every decoder gets the rule, and the bytes come back", func(t *testing.T) {
		body := `{"name":"v","NAME":null}`
		var in input
		if err := DecodeJSON(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &in); err == nil {
			t.Error("DecodeJSON accepted it")
		}
		if _, err := DecodeJSONMembers(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &in); err == nil {
			t.Error("DecodeJSONMembers accepted it")
		}
		// A destination that decodes itself still has its top level checked.
		var raw json.RawMessage
		if err := DecodeJSON(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), &raw); err == nil {
			t.Error("DecodeJSON into a RawMessage accepted it")
		}
		good := `{"name":"v"}`
		got, members, err := DecodeJSONBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(good)), &in)
		if err != nil || string(got) != good || len(members) != 1 || members[0] != "name" || in.Name.Value != "v" {
			t.Errorf("bytes %q, members %v, err %v, in %+v", got, members, err, in)
		}
	})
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
		{"OPTIONS is not exempt", origin, "OPTIONS", h{"Origin": "https://evil.example"}, 403},
		{"no content type", origin, "POST", h{"Sec-Fetch-Site": "same-origin", "Origin": origin}, 403},
		{"form post", origin, "POST", h{"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "same-origin"}, 403},
		{"text/plain json smuggling", origin, "POST", h{"Content-Type": "text/plain", "Origin": origin}, 403},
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
			// Every refusal is the same 403 UNAUTHORIZED, never 401 or 415.
			if got := decodeEnvelope(t, rec); got.Code != ops.CodeUnauthorized || got.Message != "Cross-site request refused" {
				t.Errorf("envelope = %+v", got)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
			}
		})
	}
}

// The exemption skips the origin half only. A bearer request still has to
// send the JSON content type, body or no body.
func TestCrossSiteExempt(t *testing.T) {
	check := CrossSite{AllowedOrigin: "https://haruspex.fyi", Exempt: func(r *http.Request) bool {
		return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	}}
	newReq := func(method string) *http.Request {
		req := httptest.NewRequest(method, "/api/v1/props", nil)
		req.Header.Set("Content-Type", "application/json")
		return req
	}

	req := newReq("POST")
	if check.Check(req) == nil {
		t.Fatal("a request without the exemption must still be refused")
	}
	req.Header.Set("Authorization", "Bearer abc")
	if refusal := check.Check(req); refusal != nil {
		t.Fatalf("exempt request refused: %v", refusal)
	}
	req.Header.Set("Origin", "https://evil.example")
	if refusal := check.Check(req); refusal != nil {
		t.Fatalf("a foreign origin on an exempt request is not looked at: %v", refusal)
	}

	for _, method := range []string{"POST", "PATCH", "DELETE"} {
		for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
			req := newReq(method)
			req.Header.Set("Authorization", "Bearer abc")
			req.Header.Set("Content-Type", contentType)
			refusal := check.Check(req)
			if refusal == nil || refusal.Code != ops.CodeUnauthorized || refusal.Message != "Cross-site request refused" {
				t.Errorf("%s with Content-Type %q and a bearer token: %v, want the refusal", method, contentType, refusal)
			}
		}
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

func TestMethodNotAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	MethodNotAllowed(rec, "GET, HEAD")
	if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" || rec.Header().Get("Cache-Control") != "no-store" ||
		strings.TrimSpace(rec.Body.String()) != `{"error":{"code":"VALIDATION_ERROR","message":"Method not allowed"}}` {
		t.Errorf("got %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
}

func TestNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	NotFound(rec, httptest.NewRequest("GET", "/api/v1/nope", nil))
	if rec.Code != 404 || rec.Header().Get("Cache-Control") != "no-store" ||
		strings.TrimSpace(rec.Body.String()) != `{"error":{"code":"NOT_FOUND","message":"Not found"}}` {
		t.Errorf("got %d %s", rec.Code, rec.Body.String())
	}
}

// A flush reaches the connection through the logging wrapper, whichever way
// the handler asks for it, and counts as starting the response: the status
// that went out is the one logged, and a later panic does not write an error
// body into it.
func TestLogRequestsPassesFlushesOn(t *testing.T) {
	logs := captureLogs(t)
	for name, flush := range map[string]func(http.ResponseWriter) error{
		"http.ResponseController": func(w http.ResponseWriter) error { return http.NewResponseController(w).Flush() },
		"http.Flusher": func(w http.ResponseWriter) error {
			f, ok := w.(http.Flusher)
			if !ok {
				return http.ErrNotSupported
			}
			f.Flush()
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			logs.Reset()
			rec := httptest.NewRecorder()
			Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := flush(w); err != nil {
					t.Errorf("flush: %v", err)
				}
				panic("after the response started")
			}), LogRequests, Recover).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			if !rec.Flushed || rec.Code != 200 || rec.Body.Len() != 0 {
				t.Errorf("flushed=%v status=%d body=%q, want a flushed, empty 200", rec.Flushed, rec.Code, rec.Body.String())
			}
			if !strings.Contains(logs.String(), `"status":200`) {
				t.Errorf("the request line does not carry the status that was sent: %s", logs)
			}
		})
	}
}
