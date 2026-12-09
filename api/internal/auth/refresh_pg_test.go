package auth

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

func TestReplicasShareOneRotation(t *testing.T) {
	d := testdb.New(t)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	exchange := func(ctx context.Context, grant string) (tokenResponse, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
			return tokenResponse{}, ctx.Err()
		}
		return tokenResponse{AccessToken: "access-two", RefreshToken: "grant-two", ExpiresIn: 3600}, nil
	}
	a, b := NewFromPool(Config{}, d.App), NewFromPool(Config{}, d.App)
	a.refresher.shared.call, b.refresher.shared.call = exchange, exchange
	results := make(chan refreshResult, 2)
	rotate := func(s *Service) {
		result, _ := s.refresher.refreshFor(t.Context(), "grant-one", "access-one")
		results <- result
	}
	go rotate(a)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first replica never reached Identity")
	}
	go rotate(b)
	close(release)
	for range 2 {
		select {
		case r := <-results:
			if r.outcome != refreshSucceeded || r.tokens.RefreshToken != "grant-two" {
				t.Fatalf("renewal failed: %v", r.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("renewal did not complete")
		}
	}
	// A third replica cannot hand the encrypted result to a different cookie
	// pair or spend the first replica's grant again.
	c := NewFromPool(Config{}, d.App)
	c.refresher.shared.call = exchange
	r, _ := c.refresher.refreshFor(t.Context(), "grant-one", "different-access")
	if r.outcome == refreshSucceeded || calls.Load() != 1 {
		t.Fatalf("outcome %v calls %d", r.outcome, calls.Load())
	}
}
