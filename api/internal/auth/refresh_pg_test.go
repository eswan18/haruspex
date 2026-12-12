package auth

import (
	"context"
	"fmt"
	"net/http/httptest"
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

// The renewal guard against the real claim table (DECISIONS.md, 81): what
// writes a browser_refresh_claims row, and what does not.
func TestRenewalGuardWithPostgres(t *testing.T) {
	d := testdb.New(t)
	// The server runs on the real clock here (NewFromPool), so the fake
	// identity mints tokens on it too.
	idp := newFakeIDP(t, &clock{t: time.Now()})
	cfg := baseConfig(idp.srv.URL)
	svc := NewFromPool(cfg, d.App)
	t.Cleanup(svc.Wait)
	handler := wire(svc, cfg)
	user := d.CreateUser(t, testdb.UserOpts{IDPUserID: subUser})

	claimRows := func() (rows, withResult int) {
		t.Helper()
		err := d.Owner.QueryRow(t.Context(),
			`SELECT count(*), count(result) FROM browser_refresh_claims`).Scan(&rows, &withResult)
		if err != nil {
			t.Fatal(err)
		}
		return rows, withResult
	}
	do := func(opts ...reqOpt) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/echo", nil)
		for _, o := range opts {
			o(req)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	expired := idp.sessionToken(subUser, claim("exp", time.Now().Add(-time.Minute).Unix()))

	t.Run("a forged token or a lone refresh token writes nothing and calls nobody", func(t *testing.T) {
		h, c := idp.sessionParts(subUser, claim("exp", time.Now().Add(-time.Minute).Unix()))
		forged := signES256(t, newKey(t), h, c)
		svc.refresher.loneUntil = time.Now()
		for i := range 20 {
			garbage := fmt.Sprintf("made-up-%d", i)
			for _, rec := range []*httptest.ResponseRecorder{
				do(withCookie("token", forged), withCookie("refresh_token", garbage)),
				do(withCookie("token", "garbage"), withCookie("refresh_token", garbage)),
				do(withCookie("refresh_token", garbage)),
			} {
				wantAnonymous(t, decodeBody(t, rec))
			}
		}
		if rows, _ := claimRows(); rows != 0 || idp.refreshCount() != 0 {
			t.Fatalf("claim rows %d, refresh calls %d", rows, idp.refreshCount())
		}
	})

	t.Run("a signed token with a made-up refresh token, repeated, is one claim and one call", func(t *testing.T) {
		for range 10 {
			wantAnonymous(t, decodeBody(t, do(withCookie("token", expired), withCookie("refresh_token", "made-up"))))
		}
		if rows, withResult := claimRows(); rows != 1 || withResult != 1 || idp.refreshCount() != 1 {
			t.Fatalf("claim rows %d (%d with a result), refresh calls %d", rows, withResult, idp.refreshCount())
		}
	})

	t.Run("a signed expired token with its live refresh token renews through the claim", func(t *testing.T) {
		before := idp.refreshCount()
		rec := do(withCookie("token", expired), withCookie("refresh_token", idp.newRefreshToken(subUser)))
		wantUser(t, decodeBody(t, rec), user.ID)
		if len(rec.Result().Cookies()) != 2 || idp.refreshCount() != before+1 {
			t.Fatalf("cookies %v, refresh calls %d", rec.Header().Values("Set-Cookie"), idp.refreshCount())
		}
		if rows, withResult := claimRows(); rows != 2 || withResult != 2 {
			t.Fatalf("claim rows %d (%d with a result)", rows, withResult)
		}
	})
}
