package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/api"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// These are the thin layer over the operation tests in internal/ops: a real
// ops.Service on a testdb database behind the real handlers, one success and
// the main refusals per endpoint, checking what HTTP adds: the status, the
// error envelope and the JSON member names of API.md section 3.
//
// The caller is put in the request context directly, as the authentication
// middleware would; bearer_test.go goes through the real middleware.

var ctx = context.Background()

type harness struct {
	*opstest.Env
	mux *http.ServeMux
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	env := opstest.New(t)
	mux := http.NewServeMux()
	api.Register(mux, env.Svc)
	return &harness{Env: env, mux: mux}
}

// do sends one request as caller (nil for anonymous). body "" sends none.
func (h *harness) do(caller *ops.Caller, method, path, body string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, reader)
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(httpx.WithCaller(req.Context(), caller))
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func session(u testdb.User) *ops.Caller { return opstest.Caller(u) }

// wantError checks the status and that the body is exactly the envelope
// {"error":{"code","message"}} with no other member.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	want, _ := json.Marshal(map[string]any{"error": map[string]any{"code": code, "message": message}})
	var got, wantAny any
	_ = json.Unmarshal(want, &wantAny)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("status %d, body is not JSON: %q", rec.Code, rec.Body.String())
	}
	gotJSON, _ := json.Marshal(got)
	if rec.Code != status || string(gotJSON) != string(want) {
		t.Fatalf("got %d %s\nwant %d %s", rec.Code, rec.Body.String(), status, want)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
}

// wantNoContent checks a 204 with an empty body.
func wantNoContent(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("got %d %q, want 204 with no body", rec.Code, rec.Body.String())
	}
}

// object decodes a 200 response that is a JSON object.
func object(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body is not a JSON object: %s", rec.Body.String())
	}
	return out
}

// array decodes a 200 response that is a JSON array of objects. A null body
// fails: lists are [] and never null.
func array(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "[") {
		t.Fatalf("body is not a JSON array: %s", rec.Body.String())
	}
	var out []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body is not an array of objects: %s", rec.Body.String())
	}
	return out
}

// wantMembers checks that obj has exactly these members: API.md says every
// member of a response type is always present, and nothing else is.
func wantMembers(t *testing.T, obj map[string]any, names ...string) {
	t.Helper()
	got := make([]string, 0, len(obj))
	for k := range obj {
		got = append(got, k)
	}
	sort.Strings(got)
	want := append([]string(nil), names...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("members = %v\n   want = %v", got, want)
	}
}

// wantUTC checks a timestamp member is RFC 3339 in UTC with a literal Z.
func wantUTC(t *testing.T, obj map[string]any, name string) {
	t.Helper()
	s, ok := obj[name].(string)
	if !ok || !strings.HasSuffix(s, "Z") {
		t.Errorf("%s = %v, want an RFC 3339 UTC string ending in Z", name, obj[name])
		return
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
		t.Errorf("%s = %q: %v", name, s, err)
	}
}

func find(list []map[string]any, key string, value int64) map[string]any {
	for _, o := range list {
		if n, ok := o[key].(float64); ok && int64(n) == value {
			return o
		}
	}
	return nil
}

var competitionMembers = []string{"id", "name", "forecasts_open_date", "forecasts_close_date", "end_date",
	"is_private", "created_by_user_id", "created_at", "updated_at"}
