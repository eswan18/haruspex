package notify

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A redirect from Pub/Sub is not followed: the body and the token stay where
// they were sent, and the publish fails as a refusal, without retries.
func TestPubSubClientDoesNotFollowRedirects(t *testing.T) {
	noBackoff(t)
	elsewhere := newPubSubStub(t, ok("stolen"))
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		pubsub := newPubSubStub(t, func(_ int, w http.ResponseWriter) {
			w.Header().Set("Location", elsewhere.server.URL+"/steal")
			w.WriteHeader(status)
		})
		s := newHTTPSink(pubSubHTTPClient(), pubsub.server.URL, staticToken, "p", "t")
		_, err := s.publish(context.Background(), []byte(`{"a":1}`))
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Pub/Sub answered %d", status)) {
			t.Fatalf("status %d: err = %v", status, err)
		}
		if got := pubsub.calls.Load(); got != 1 {
			t.Errorf("status %d: %d attempts, want 1 (a redirect is not retried)", status, got)
		}
		if got := elsewhere.calls.Load(); got != 0 {
			t.Fatalf("status %d: the redirect was followed %d times", status, got)
		}
		if strings.Contains(err.Error(), secretToken) {
			t.Fatalf("the error carries the token: %v", err)
		}
	}
}

func TestPubSubClientHasATimeout(t *testing.T) {
	c := pubSubHTTPClient()
	if c.Timeout != publishAttemptTimeout || c.Timeout <= 0 || c.Timeout >= 30*time.Second {
		t.Fatalf("Timeout = %v", c.Timeout)
	}
}
