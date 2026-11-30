package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pubSubStub stands in for Pub/Sub's REST API. answer decides each response;
// every request is kept for the test to look at.
type pubSubStub struct {
	t      *testing.T
	server *httptest.Server
	calls  atomic.Int32
	answer func(call int, w http.ResponseWriter)

	path, auth, contentType string
	body                    []byte
}

func newPubSubStub(t *testing.T, answer func(call int, w http.ResponseWriter)) *pubSubStub {
	t.Helper()
	s := &pubSubStub{t: t, answer: answer}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := int(s.calls.Add(1))
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		s.path = r.URL.EscapedPath()
		s.auth = r.Header.Get("Authorization")
		s.contentType = r.Header.Get("Content-Type")
		s.body, _ = io.ReadAll(r.Body)
		answer(call, w)
	}))
	t.Cleanup(s.server.Close)
	return s
}

func ok(id string) func(int, http.ResponseWriter) {
	return func(_ int, w http.ResponseWriter) {
		_, _ = io.WriteString(w, `{"messageIds":["`+id+`"]}`)
	}
}

func noBackoff(t *testing.T) {
	t.Helper()
	old := publishBackoff
	publishBackoff = []time.Duration{0, 0}
	t.Cleanup(func() { publishBackoff = old })
}

const secretToken = "ya29.this-must-never-be-seen"

func staticToken() (string, error) { return secretToken, nil }

func TestHTTPSinkPublishesOneMessageWithTheEventAsItsData(t *testing.T) {
	stub := newPubSubStub(t, ok("1234567890"))
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "ethans-services", "haruspex-events-staging")

	data := []byte(`{"event_type":"competition.member_added","notify":[{"email":"a@example.com","name":"A <b>"}]}`)
	id, err := sink.publish(context.Background(), data)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if id != "1234567890" {
		t.Errorf("id = %q", id)
	}
	if stub.path != "/v1/projects/ethans-services/topics/haruspex-events-staging:publish" {
		t.Errorf("path = %q", stub.path)
	}
	if stub.auth != "Bearer "+secretToken {
		t.Errorf("Authorization = %q", stub.auth)
	}
	if stub.contentType != "application/json" {
		t.Errorf("Content-Type = %q", stub.contentType)
	}

	// Exactly one message, whose data is the event's bytes in standard
	// base64, with no attributes and no ordering key: what the client
	// library sent, and what comms reads.
	var sent struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(stub.body, &sent); err != nil {
		t.Fatalf("request body is not JSON: %v; %s", err, stub.body)
	}
	if len(sent.Messages) != 1 || len(sent.Messages[0]) != 1 {
		t.Fatalf("messages = %s, want one message with only `data`", stub.body)
	}
	var encoded string
	if err := json.Unmarshal(sent.Messages[0]["data"], &encoded); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || string(decoded) != string(data) {
		t.Errorf("data decodes to %q (err %v), want the event's bytes", decoded, err)
	}
}

func TestHTTPSinkEscapesTheProjectAndTopic(t *testing.T) {
	stub := newPubSubStub(t, ok("1"))
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "a/b", "t?x=1#y")
	if _, err := sink.publish(context.Background(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if stub.path != "/v1/projects/a%2Fb/topics/t%3Fx=1%23y:publish" {
		t.Errorf("path = %q: a name must not be able to change the request's path or query", stub.path)
	}
}

func TestHTTPSinkWithNoTokenSendsNoAuthorization(t *testing.T) {
	stub := newPubSubStub(t, ok("1"))
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, nil, "p", "t")
	if _, err := sink.publish(context.Background(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if stub.auth != "" {
		t.Errorf("Authorization = %q, want none (the emulator)", stub.auth)
	}
}

func TestHTTPSinkRetriesWhatSaysNothingAboutTheMessage(t *testing.T) {
	noBackoff(t)
	for _, status := range []int{500, 502, 503, 504, 429} {
		stub := newPubSubStub(t, func(call int, w http.ResponseWriter) {
			if call < 3 {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"code":503,"message":"try later","status":"UNAVAILABLE"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"messageIds":["77"]}`)
		})
		sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "p", "t")
		id, err := sink.publish(context.Background(), []byte("{}"))
		if err != nil || id != "77" {
			t.Errorf("%d then success: id %q, err %v", status, id, err)
		}
		if got := stub.calls.Load(); got != 3 {
			t.Errorf("%d: %d requests, want 3", status, got)
		}
	}
}

func TestHTTPSinkGivesUpAfterThreeAttempts(t *testing.T) {
	noBackoff(t)
	stub := newPubSubStub(t, func(_ int, w http.ResponseWriter) { w.WriteHeader(503) })
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "p", "t")
	_, err := sink.publish(context.Background(), []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "Pub/Sub answered 503") {
		t.Fatalf("err = %v", err)
	}
	if got := stub.calls.Load(); got != publishAttempts {
		t.Errorf("%d requests, want %d", got, publishAttempts)
	}
}

func TestHTTPSinkDoesNotRetryARefusal(t *testing.T) {
	noBackoff(t)
	for _, status := range []int{400, 401, 403, 404} {
		stub := newPubSubStub(t, func(_ int, w http.ResponseWriter) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":403,"message":"User not authorized to perform this action.","status":"PERMISSION_DENIED"}}`)
		})
		sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "p", "t")
		_, err := sink.publish(context.Background(), []byte("{}"))
		if err == nil || !strings.Contains(err.Error(), "PERMISSION_DENIED: User not authorized") {
			t.Errorf("%d: err = %v, want the API's own explanation", status, err)
		}
		if got := stub.calls.Load(); got != 1 {
			t.Errorf("%d: %d requests, want 1", status, got)
		}
		if err != nil && strings.Contains(err.Error(), secretToken) {
			t.Errorf("%d: the error carries the token: %v", status, err)
		}
	}
}

func TestHTTPSinkAnAnswerWithNoIDIsAnErrorAndNotRetried(t *testing.T) {
	noBackoff(t)
	for _, body := range []string{`{}`, `{"messageIds":[]}`, `{"messageIds":[""]}`, `not json`, `{"messageIds":["1","2"]}`} {
		stub := newPubSubStub(t, func(_ int, w http.ResponseWriter) { _, _ = io.WriteString(w, body) })
		sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "p", "t")
		if _, err := sink.publish(context.Background(), []byte("{}")); err == nil {
			t.Errorf("body %q: no error", body)
		}
		if got := stub.calls.Load(); got != 1 {
			t.Errorf("body %q: %d requests, want 1 (the message may have been published)", body, got)
		}
	}
}

func TestHTTPSinkTokenFailureIsRetriedAndNeverPrinted(t *testing.T) {
	noBackoff(t)
	stub := newPubSubStub(t, ok("9"))
	calls := 0
	token := func() (string, error) {
		calls++
		if calls < 2 {
			return "", errors.New("metadata server unreachable")
		}
		return secretToken, nil
	}
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, token, "p", "t")
	id, err := sink.publish(context.Background(), []byte("{}"))
	if err != nil || id != "9" {
		t.Fatalf("id %q, err %v", id, err)
	}

	always := func() (string, error) { return "", errors.New("metadata server unreachable") }
	sink = newHTTPSink(stub.server.Client(), stub.server.URL, always, "p", "t")
	_, err = sink.publish(context.Background(), []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "getting a Google access token: metadata server unreachable") {
		t.Errorf("err = %v", err)
	}
}

func TestHTTPSinkStopsWhenTheCallerGivesUp(t *testing.T) {
	old := publishBackoff
	publishBackoff = []time.Duration{time.Hour, time.Hour}
	t.Cleanup(func() { publishBackoff = old })

	stub := newPubSubStub(t, func(_ int, w http.ResponseWriter) { w.WriteHeader(503) })
	sink := newHTTPSink(stub.server.Client(), stub.server.URL, staticToken, "p", "t")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := sink.publish(ctx, []byte("{}"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the caller's deadline", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("publish outlived the caller's context")
	}
}

func TestHTTPSinkANetworkFailureIsRetried(t *testing.T) {
	noBackoff(t)
	stub := newPubSubStub(t, ok("1"))
	url := stub.server.URL
	stub.server.Close() // nothing listens there now
	sink := newHTTPSink(http.DefaultClient, url, staticToken, "p", "t")
	_, err := sink.publish(context.Background(), []byte("{}"))
	if err == nil {
		t.Fatal("no error from a server that is not there")
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Errorf("the error carries the token: %v", err)
	}
}

// With the emulator's address set, as the client library honoured, the real
// constructor talks to it over plain HTTP and looks for no credentials.
func TestNewPubSubSinkUsesTheEmulatorWhenSet(t *testing.T) {
	stub := newPubSubStub(t, ok("42"))
	t.Setenv("PUBSUB_EMULATOR_HOST", strings.TrimPrefix(stub.server.URL, "http://"))
	s, err := newPubSubSink(context.Background(), "p", "t")
	if err != nil {
		t.Fatalf("newPubSubSink: %v", err)
	}
	id, err := s.publish(context.Background(), []byte(`{"a":1}`))
	if err != nil || id != "42" {
		t.Fatalf("id %q, err %v", id, err)
	}
	if stub.auth != "" {
		t.Errorf("Authorization = %q, want none", stub.auth)
	}
	if err := s.close(); err != nil {
		t.Errorf("close: %v", err)
	}
}
