package db_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func setting(ctx context.Context, t *testing.T, q db.Querier, name string) string {
	t.Helper()
	var v string
	if err := q.QueryRow(ctx, `SELECT current_setting($1)`, name).Scan(&v); err != nil {
		t.Fatalf("current_setting(%s): %v", name, err)
	}
	return v
}

// limitSettings are the settings WithRLS sets, with what Postgres shows for
// db.DefaultLimits and the JIT threshold.
var limitSettings = map[string]string{
	"statement_timeout":                   "15s",
	"idle_in_transaction_session_timeout": "10s",
	"lock_timeout":                        "5s",
	"jit_above_cost":                      "1e+06",
}

func TestWithRLSSetsTheLimitsForTheTransactionOnly(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()

	if got := d.App.Limits(); got != db.DefaultLimits {
		t.Fatalf("Open gave the pool %+v, want DefaultLimits %+v", got, db.DefaultLimits)
	}

	// What a bare query sees: the server's (or role's) defaults.
	outside := map[string]string{}
	for name, inside := range limitSettings {
		outside[name] = setting(ctx, t, d.App, name)
		if outside[name] == inside {
			t.Fatalf("%s is already %s outside a transaction, so this test proves nothing", name, inside)
		}
	}

	for name, run := range map[string]func(func(pgx.Tx) error) error{
		"WithRLS(User)":   func(fn func(pgx.Tx) error) error { return d.App.WithRLS(ctx, db.User(42), fn) },
		"WithRLS(Nobody)": func(fn func(pgx.Tx) error) error { return d.App.WithRLS(ctx, db.Nobody, fn) },
		"WithoutUser":     func(fn func(pgx.Tx) error) error { return d.App.WithoutUser(ctx, fn) },
	} {
		if err := run(func(tx pgx.Tx) error {
			for key, want := range limitSettings {
				if got := setting(ctx, t, tx, key); got != want {
					t.Errorf("%s: %s = %q inside the transaction, want %q", name, key, got, want)
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// Transaction-local: none may leak to whoever next uses a pooled
	// connection. Ask more times than there are connections.
	for i := 0; i < 25; i++ {
		for name, want := range outside {
			if got := setting(ctx, t, d.App, name); got != want {
				t.Fatalf("a bare query saw %s = %q left over from a transaction, want %q", name, got, want)
			}
		}
	}

	// A pool with other limits shares the connections and sets its own.
	short := d.App.WithLimits(db.Limits{Statement: 1500 * time.Millisecond, IdleInTransaction: 2 * time.Second, LockWait: 250 * time.Microsecond})
	if err := short.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		for name, want := range map[string]string{
			"statement_timeout":                   "1500ms",
			"idle_in_transaction_session_timeout": "2s",
			// Under a millisecond rounds up rather than turning the limit off.
			"lock_timeout": "1ms",
		} {
			if got := setting(ctx, t, tx, name); got != want {
				t.Errorf("WithLimits: %s = %q, want %q", name, got, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// shortLimits are DefaultLimits with one limit cut short, so a test can
// outlive it in well under a second.
func shortLimits(change func(*db.Limits)) db.Limits {
	l := db.DefaultLimits
	change(&l)
	return l
}

func wantTimeout(t *testing.T, err error, want db.Timeout) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %s", want)
	}
	got, ok := db.TimeoutOf(err)
	if !ok || got != want {
		t.Fatalf("TimeoutOf(%v) = %q, %v; want %q", err, got, ok, want)
	}
	if _, ok := db.AsViolation(err); ok {
		t.Errorf("a timeout must not be a Violation: %v", err)
	}
}

func TestAStatementThatOutlivesStatementTimeoutIsCancelled(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	pool := d.App.WithLimits(shortLimits(func(l *db.Limits) { l.Statement = 100 * time.Millisecond }))

	start := time.Now()
	err := pool.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT pg_sleep(5)`)
		return err
	})
	wantTimeout(t, err, db.StatementTimeout)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v; the statement was not cut short", elapsed)
	}
	// The connection is fine afterwards.
	if err := pool.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1`)
		return err
	}); err != nil {
		t.Errorf("next transaction: %v", err)
	}
}

func TestAStatementThatWaitsPastLockTimeoutFails(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	pool := d.App.WithLimits(shortLimits(func(l *db.Limits) { l.LockWait = 100 * time.Millisecond }))

	// The owner holds the table, as a migration would.
	holder, err := d.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `LOCK TABLE categories IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	err = pool.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT count(*) FROM categories`)
		return err
	})
	wantTimeout(t, err, db.LockTimeout)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %v; the lock wait was not cut short", elapsed)
	}
}

func TestATransactionIdlePastItsTimeoutIsEnded(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	pool := d.App.WithLimits(shortLimits(func(l *db.Limits) { l.IdleInTransaction = 100 * time.Millisecond }))

	err := pool.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		time.Sleep(600 * time.Millisecond) // the server gives up on us meanwhile
		_, err := tx.Exec(ctx, `SELECT 1`)
		return err
	})
	wantTimeout(t, err, db.IdleInTransactionTimeout)

	// The pool drops the ended connection rather than handing it out again.
	for i := 0; i < 15; i++ {
		if err := pool.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT 1`)
			return err
		}); err != nil {
			t.Fatalf("transaction %d after the timeout: %v", i, err)
		}
	}
}

// A context deadline (the server's per-request one) ends a query in a
// transaction and on the bare pool alike, which has no statement_timeout.
func TestAContextDeadlineEndsTheQuery(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)

	for name, run := range map[string]func(ctx context.Context) error{
		"WithRLS": func(ctx context.Context) error {
			return d.App.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `SELECT pg_sleep(5)`)
				return err
			})
		},
		"bare pool": func(ctx context.Context) error {
			_, err := d.App.Exec(ctx, `SELECT pg_sleep(5)`)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			err := run(ctx)
			wantTimeout(t, err, db.ContextDeadline)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Errorf("took %v; the deadline did not end the query", elapsed)
			}
		})
	}

	t.Run("a cancelled context is not a timeout", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		_, err := d.App.Exec(ctx, `SELECT pg_sleep(5)`)
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if got, ok := db.TimeoutOf(err); ok {
			t.Errorf("TimeoutOf = %q, want none", got)
		}
	})
}

func TestTimeoutOfClassifies(t *testing.T) {
	t.Parallel()
	pg := func(code, message string) error {
		return fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code, Message: message})
	}
	for _, c := range []struct {
		err  error
		want db.Timeout
	}{
		{pg("57014", "canceling statement due to statement timeout"), db.StatementTimeout},
		{pg("57014", "canceling statement due to user request"), db.QueryCanceled},
		{pg("55P03", "canceling statement due to lock timeout"), db.LockTimeout},
		{pg("25P03", "terminating connection due to idle-in-transaction timeout"), db.IdleInTransactionTimeout},
		{fmt.Errorf("querying: %w", context.DeadlineExceeded), db.ContextDeadline},
	} {
		if got, ok := db.TimeoutOf(c.err); !ok || got != c.want {
			t.Errorf("TimeoutOf(%v) = %q, %v; want %q", c.err, got, ok, c.want)
		}
	}
	for _, err := range []error{nil, errors.New("plain"), strconv.ErrSyntax, context.Canceled, pg("23505", "duplicate key")} {
		if got, ok := db.TimeoutOf(err); ok {
			t.Errorf("TimeoutOf(%v) = %q, want none", err, got)
		}
	}
}
