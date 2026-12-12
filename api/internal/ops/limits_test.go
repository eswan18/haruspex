package ops_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// A database call ended by a time limit is the operation's ordinary
// DATABASE_ERROR, with its usual message, and the log line says it timed
// out and which limit did it.
func TestATimeoutIsTheOperationsDatabaseErrorAndIsLoggedAsOne(t *testing.T) {
	d := testdb.New(t)
	ctx := context.Background()

	// The owner holds forecasts, as a migration would, so reading
	// v_forecasts waits for the lock.
	holder, err := d.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `LOCK TABLE forecasts IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		pool  *db.Pool
		ctx   func() (context.Context, context.CancelFunc)
		limit db.Timeout
	}{
		{
			name:  "lock_timeout",
			pool:  d.App.WithLimits(db.Limits{Statement: 10 * time.Second, IdleInTransaction: 10 * time.Second, LockWait: 100 * time.Millisecond}),
			ctx:   func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) },
			limit: db.LockTimeout,
		},
		{
			name:  "statement_timeout",
			pool:  d.App.WithLimits(db.Limits{Statement: 100 * time.Millisecond, IdleInTransaction: 10 * time.Second, LockWait: 10 * time.Second}),
			ctx:   func() (context.Context, context.CancelFunc) { return context.WithCancel(ctx) },
			limit: db.StatementTimeout,
		},
		{
			name:  "the request's deadline",
			pool:  d.App,
			ctx:   func() (context.Context, context.CancelFunc) { return context.WithTimeout(ctx, 200*time.Millisecond) },
			limit: db.ContextDeadline,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			svc := ops.New(ops.Options{Pool: c.pool, Log: slog.New(slog.NewTextHandler(&logs, nil))})
			callCtx, cancel := c.ctx()
			defer cancel()

			start := time.Now()
			_, err := svc.ListForecasts(callCtx, nil, ops.ForecastFilter{})
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("took %v", elapsed)
			}
			var opErr *ops.Error
			if !errors.As(err, &opErr) || opErr.Code != ops.CodeDatabase || opErr.Message != "Failed to retrieve forecasts" {
				t.Fatalf("err = %v, want DATABASE_ERROR: Failed to retrieve forecasts", err)
			}
			if got, ok := db.TimeoutOf(err); !ok || got != c.limit {
				t.Errorf("TimeoutOf = %q, %v; want %q (the cause is kept for the request log)", got, ok, c.limit)
			}
			line := logs.String()
			for _, want := range []string{
				`msg="Failed to retrieve forecasts (timed out: ` + string(c.limit) + `)"`,
				"operation=getForecasts",
				"timeout=" + string(c.limit),
			} {
				if !strings.Contains(line, want) {
					t.Errorf("log %q lacks %q", line, want)
				}
			}
		})
	}
}
