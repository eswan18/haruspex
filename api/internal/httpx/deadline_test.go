package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// The deadline reaches the handler's context and cancels what waits on it;
// the middleware itself writes nothing, so the handler answers as it would
// any failure.
func TestWithDeadlineCancelsTheHandler(t *testing.T) {
	var waited time.Duration
	var cause error
	h := WithDeadline(50 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		select {
		case <-r.Context().Done():
			cause = r.Context().Err()
		case <-time.After(5 * time.Second):
		}
		waited = time.Since(start)
		WriteError(w, r, ops.Database("Failed to retrieve forecasts").WithCause(fmt.Errorf("querying: %w", cause)))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/forecasts", nil))

	if !errors.Is(cause, context.DeadlineExceeded) {
		t.Fatalf("handler's context ended with %v, want DeadlineExceeded", cause)
	}
	if waited > 2*time.Second {
		t.Errorf("handler waited %v", waited)
	}
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"code":"DATABASE_ERROR","message":"Failed to retrieve forecasts"`) {
		t.Errorf("got %d %s", rec.Code, rec.Body.String())
	}
}

func TestWithDeadlineLeavesAFastHandlerAlone(t *testing.T) {
	var deadline time.Time
	var ok bool
	h := WithDeadline(time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadline, ok = r.Context().Deadline()
		w.WriteHeader(204)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/me", nil))
	if rec.Code != 204 {
		t.Errorf("status %d", rec.Code)
	}
	if !ok || time.Until(deadline) < 50*time.Second || time.Until(deadline) > time.Minute {
		t.Errorf("deadline %v (%v), want about a minute from now", deadline, ok)
	}
}

// A 500 whose cause is a database timeout says so in the request's log
// line; the body is the usual envelope.
func TestWriteErrorLogsATimeoutAsOne(t *testing.T) {
	for _, c := range []struct {
		cause error
		limit string
	}{
		{&pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"}, "statement_timeout"},
		{&pgconn.PgError{Code: "55P03", Message: "canceling statement due to lock timeout"}, "lock_timeout"},
		{fmt.Errorf("querying: %w", context.DeadlineExceeded), "context_deadline"},
	} {
		logs := captureLogs(t)
		rec := httptest.NewRecorder()
		WriteError(rec, httptest.NewRequest("GET", "/api/v1/forecasts", nil), ops.Database("Failed to retrieve forecasts").WithCause(c.cause))
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"message":"Failed to retrieve forecasts"`) {
			t.Errorf("%s: got %d %s", c.limit, rec.Code, rec.Body.String())
		}
		line := logs.String()
		if !strings.Contains(line, "Request failed: timed out ("+c.limit+")") || !strings.Contains(line, c.limit) {
			t.Errorf("%s: log %q does not say it timed out", c.limit, line)
		}
	}

	logs := captureLogs(t)
	WriteError(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/forecasts", nil), ops.Database("Failed").WithCause(errors.New("boom")))
	if line := logs.String(); !strings.Contains(line, "Request failed") || strings.Contains(line, "timed out") {
		t.Errorf("an ordinary failure's log %q", line)
	}
}
