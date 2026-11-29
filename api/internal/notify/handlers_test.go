package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const unsubType = PropAdded

func handlerFixture(t *testing.T) (*Handlers, *MemStore, string) {
	t.Helper()
	store := &MemStore{}
	h := NewHandlers(NewSigner(testSecret), NewPreferences(store), testBase, quietLog())
	tok, err := NewSigner(testSecret).Sign(7, unsubType)
	if err != nil {
		t.Fatal(err)
	}
	return h, store, tok
}

func unsubURL(token string) string {
	return testBase + "/api/unsubscribe?t=" + url.QueryEscape(token)
}

// What a mail client's one-click unsubscribe sends: RFC 8058's fixed body.
func oneClick(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, unsubURL(token), strings.NewReader("List-Unsubscribe=One-Click"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// What the page's form sends.
func formPost(token string, enabled bool) *http.Request {
	body := "enabled=false"
	if enabled {
		body = "enabled=true"
	}
	r := httptest.NewRequest(http.MethodPost, unsubURL(token), strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	return r
}

func do(h http.HandlerFunc, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func TestOneClickTurnsItOffAndAnswersABare200(t *testing.T) {
	h, store, tok := handlerFixture(t)
	w := do(h.Unsubscribe, oneClick(tok))
	if w.Code != 200 || w.Body.String() != "Unsubscribed. You will not get these again." {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("content-type = %q", ct)
	}
	if want := []MemSet{{7, unsubType, false}}; !reflect.DeepEqual(store.Sets, want) {
		t.Errorf("writes = %v, want %v", store.Sets, want)
	}
}

func TestPageFormGets303BackToThePageWhichSaysWhatHappened(t *testing.T) {
	h, store, tok := handlerFixture(t)
	w := do(h.Unsubscribe, formPost(tok, false))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", w.Code)
	}
	want := testBase + "/unsubscribe?t=" + EncodeURIComponent(tok) + "&done=off"
	if got := w.Header().Get("Location"); got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if w.Body.Len() != 0 {
		t.Errorf("redirect has a body: %q", w.Body.String())
	}
	if len(store.Sets) != 1 || store.Sets[0].Enabled {
		t.Errorf("writes = %v", store.Sets)
	}
}

func TestUndoTurnsItBackOn(t *testing.T) {
	h, store, tok := handlerFixture(t)
	w := do(h.Unsubscribe, formPost(tok, true))
	if w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "&done=on") {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	if want := []MemSet{{7, unsubType, true}}; !reflect.DeepEqual(store.Sets, want) {
		t.Errorf("writes = %v", store.Sets)
	}
	// Without Accept: text/html the same request is a mail client's: 200.
	r := httptest.NewRequest(http.MethodPost, unsubURL(tok), strings.NewReader("enabled=true"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := do(h.Unsubscribe, r); w.Code != 200 || w.Body.String() != "Turned back on." {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

func TestRefusesATokenThatProvesNothingAndWritesNothing(t *testing.T) {
	h, store, _ := handlerFixture(t)
	manual, _ := NewSigner(testSecret).Sign(7, ManualEmail)
	missing := httptest.NewRequest(http.MethodPost, testBase+"/api/unsubscribe", nil)
	for name, r := range map[string]*http.Request{
		"bad signature":                oneClick("7:competition.prop_added:deadbeef"),
		"missing":                      missing,
		"empty":                        httptest.NewRequest(http.MethodPost, testBase+"/api/unsubscribe?t=", nil),
		"well signed, cannot be muted": oneClick(manual),
	} {
		w := do(h.Unsubscribe, r)
		if w.Code != 400 || w.Body.String() != "This unsubscribe link is not valid." ||
			w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("%s: %d %q %q", name, w.Code, w.Body.String(), w.Header().Get("Content-Type"))
		}
	}
	if len(store.Sets) != 0 {
		t.Errorf("writes = %v, want none", store.Sets)
	}
}

func TestSaysSoPlainlyWhenTheWriteFails(t *testing.T) {
	h, store, tok := handlerFixture(t)
	store.SetErr = errors.New("db down")
	// A mail client retries a 500; it must not be told the unsubscribe stuck.
	w := do(h.Unsubscribe, oneClick(tok))
	if w.Code != 500 || w.Body.String() != "Something went wrong. Please try again." ||
		w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
}

func TestNoSecretIsA500NotA400(t *testing.T) {
	h, _, _ := handlerFixture(t)
	h.Signer = NewSigner("")
	w := do(h.Unsubscribe, oneClick("7:competition.prop_added:abcd"))
	if w.Code != 500 {
		t.Fatalf("status = %d", w.Code)
	}
}

// How `enabled` is read (Q11 and the default).
func TestEnabledComesFromTheQueryThenTheBodyDefaultingToOff(t *testing.T) {
	h, store, tok := handlerFixture(t)
	post := func(rawQueryExtra, contentType, body string) {
		r := httptest.NewRequest(http.MethodPost, unsubURL(tok)+rawQueryExtra, strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		if w := do(h.Unsubscribe, r); w.Code != 200 {
			t.Fatalf("status = %d", w.Code)
		}
	}
	const form = "application/x-www-form-urlencoded"
	cases := []struct {
		name                     string
		extra, contentType, body string
		want                     bool
	}{
		{"query true", "&enabled=true", "", "", true},
		{"query anything else is false", "&enabled=yes", "", "", false},
		{"query empty is false", "&enabled=", "", "", false},
		{"query wins over the body (Q11)", "&enabled=true", form, "List-Unsubscribe=One-Click", true},
		{"query false beats body true", "&enabled=false", form, "enabled=true", false},
		{"body true", "", form, "enabled=true", true},
		{"body one-click means off", "", form, "List-Unsubscribe=One-Click", false},
		{"no body", "", "", "", false},
		{"not a form", "", "application/json", `{"enabled":"true"}`, false},
		{"multipart", "", "multipart/form-data; boundary=xx",
			"--xx\r\nContent-Disposition: form-data; name=\"enabled\"\r\n\r\ntrue\r\n--xx--\r\n", true},
	}
	for _, tc := range cases {
		store.Sets = nil
		post(tc.extra, tc.contentType, tc.body)
		if len(store.Sets) != 1 || store.Sets[0].Enabled != tc.want {
			t.Errorf("%s: writes = %v, want enabled=%v", tc.name, store.Sets, tc.want)
		}
	}
}

func TestRedirectOriginFallsBackToTheRequest(t *testing.T) {
	h, _, tok := handlerFixture(t)
	h.BaseURL = ""
	r := formPost(tok, false)
	r.Host = "app.example"
	r.Header.Set("X-Forwarded-Proto", "https")
	w := do(h.Unsubscribe, r)
	if got := w.Header().Get("Location"); !strings.HasPrefix(got, "https://app.example/unsubscribe?t=") {
		t.Errorf("Location = %q", got)
	}
}

func TestOnlyPostActs(t *testing.T) {
	h, store, tok := handlerFixture(t)
	r := httptest.NewRequest(http.MethodGet, unsubURL(tok), nil)
	if w := do(h.Unsubscribe, r); w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Fatalf("GET: %d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	if len(store.Sets) != 0 {
		t.Fatal("a GET wrote")
	}
	// Through a mux the same.
	mux := http.NewServeMux()
	h.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, unsubURL(tok), nil))
	if w.Code != 405 {
		t.Errorf("mux GET: %d", w.Code)
	}
}

func TestTheTokenIsNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	h, _, tok := handlerFixture(t)
	h.Log = slog.New(slog.NewTextHandler(&buf, nil))
	do(h.Unsubscribe, oneClick(tok))
	do(h.Unsubscribe, oneClick("7:competition.prop_added:deadbeef"))
	out := buf.String()
	sig := tok[strings.LastIndex(tok, ":")+1:]
	if strings.Contains(out, sig) || strings.Contains(out, "deadbeef") || !strings.Contains(out, "tokenLength=") {
		t.Errorf("log:\n%s", out)
	}
}

// E56.
func TestPreviewVerifiesWithoutWriting(t *testing.T) {
	h, store, tok := handlerFixture(t)
	r := httptest.NewRequest(http.MethodGet, testBase+"/api/v1/unsubscribe-preview?t="+url.QueryEscape(tok), nil)
	w := do(h.UnsubscribePreview, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, map[string]string{"type": "competition.prop_added"}) {
		t.Fatalf("body = %q (%v)", w.Body.String(), err)
	}
	if len(store.Sets) != 0 {
		t.Error("the preview wrote")
	}
}

func TestPreviewRefusesWhatCannotBeVerified(t *testing.T) {
	h, store, _ := handlerFixture(t)
	manual, _ := NewSigner(testSecret).Sign(7, ManualEmail)
	other, _ := NewSigner("other").Sign(7, PropAdded)
	for name, rawURL := range map[string]string{
		"missing":      "/api/v1/unsubscribe-preview",
		"empty":        "/api/v1/unsubscribe-preview?t=",
		"malformed":    "/api/v1/unsubscribe-preview?t=not-a-token",
		"wrong secret": "/api/v1/unsubscribe-preview?t=" + url.QueryEscape(other),
		"cannot mute":  "/api/v1/unsubscribe-preview?t=" + url.QueryEscape(manual),
	} {
		w := do(h.UnsubscribePreview, httptest.NewRequest(http.MethodGet, testBase+rawURL, nil))
		want := `{"error":{"code":"VALIDATION_ERROR","message":"This unsubscribe link is not valid."}}` + "\n"
		if w.Code != 400 || w.Body.String() != want || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
	_ = store
}

func TestPreviewWithNoSecretIs500(t *testing.T) {
	h, _, _ := handlerFixture(t)
	h.Signer = NewSigner("")
	w := do(h.UnsubscribePreview, httptest.NewRequest(http.MethodGet, testBase+"/api/v1/unsubscribe-preview?t=7:competition.prop_added:ab", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), `"UNKNOWN_ERROR"`) {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
}

func TestRegisterMountsBothRoutes(t *testing.T) {
	h, store, tok := handlerFixture(t)
	mux := http.NewServeMux()
	h.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, oneClick(tok))
	if w.Code != 200 || len(store.Sets) != 1 {
		t.Errorf("POST: %d %v", w.Code, store.Sets)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/unsubscribe-preview?t="+url.QueryEscape(tok), nil))
	if w.Code != 200 {
		t.Errorf("GET preview: %d", w.Code)
	}
	_ = context.Background
}
