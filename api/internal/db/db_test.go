package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func currentUserID(ctx context.Context, t *testing.T, q db.Querier) *int32 {
	t.Helper()
	var id *int32
	if err := q.QueryRow(ctx, `SELECT current_user_id()`).Scan(&id); err != nil {
		t.Fatalf("current_user_id(): %v", err)
	}
	return id
}

func TestWithRLSSetsTheCurrentUserForTheTransactionOnly(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()

	err := d.App.WithRLS(ctx, db.User(42), func(tx pgx.Tx) error {
		if id := currentUserID(ctx, t, tx); id == nil || *id != 42 {
			t.Errorf("inside WithRLS current_user_id() = %v, want 42", id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Nobody binds NULL; the helper function must read that as "no user".
	for name, run := range map[string]func(func(pgx.Tx) error) error{
		"WithRLS(Nobody)": func(fn func(pgx.Tx) error) error { return d.App.WithRLS(ctx, db.Nobody, fn) },
		"WithoutUser":     func(fn func(pgx.Tx) error) error { return d.App.WithoutUser(ctx, fn) },
	} {
		if err := run(func(tx pgx.Tx) error {
			if id := currentUserID(ctx, t, tx); id != nil {
				t.Errorf("%s: current_user_id() = %d, want NULL", name, *id)
			}
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// The setting is transaction-local: it must not leak to whoever next
	// uses a pooled connection. Ask more times than there are connections.
	for i := 0; i < 25; i++ {
		if id := currentUserID(ctx, t, d.App); id != nil {
			t.Fatalf("a bare query saw user %d left over from an earlier transaction", *id)
		}
	}
}

func TestWithRLSCommitsOnSuccessAndRollsBackOnErrorAndPanic(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	insert := func(tx pgx.Tx, name string) {
		t.Helper()
		// feature_flags has no row-level security, and app_user may insert
		// into it, so the row's fate depends on the transaction alone.
		if _, err := tx.Exec(ctx, `INSERT INTO feature_flags (name, enabled) VALUES ($1, true)`, name); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	exists := func(name string) bool {
		t.Helper()
		var n int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM feature_flags WHERE name = $1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	if err := d.App.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error { insert(tx, "kept"); return nil }); err != nil {
		t.Fatal(err)
	}
	if !exists("kept") {
		t.Error("a successful transaction was not committed")
	}

	sentinel := errors.New("refused")
	err := d.App.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error { insert(tx, "from-error"); return sentinel })
	if err != sentinel {
		t.Errorf("fn's error must come back unchanged, got %v", err)
	}
	if exists("from-error") {
		t.Error("an errored transaction was committed")
	}

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("the panic should continue, recovered %v", r)
			}
		}()
		_ = d.App.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error { insert(tx, "from-panic"); panic("boom") })
	}()
	if exists("from-panic") {
		t.Error("a panicked transaction was committed")
	}

	// And the pool is still healthy afterwards.
	if err := d.App.Ping(ctx); err != nil {
		t.Errorf("pool unusable after rollback and panic: %v", err)
	}
}

// A failed COMMIT has already ended the transaction, so there is nothing left
// to roll back and the error says only what Postgres refused. (The deferred
// constraints make a failed COMMIT an ordinary refusal.)
func TestAFailedCommitIsNotReportedAsAFailedRollback(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
	_, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})

	err := d.App.WithRLS(ctx, db.User(admin.ID), func(tx pgx.Tx) error {
		// A duplicate label: the unique constraint is deferred to COMMIT.
		_, err := tx.Exec(ctx, `UPDATE prop_options SET text = 'A' WHERE id = $1`, options[1].ID)
		return err
	})
	if !db.IsUniqueViolation(err) || !strings.HasPrefix(err.Error(), "committing transaction: ") {
		t.Fatalf("want a unique violation at commit, got %v", err)
	}
	if strings.Contains(err.Error(), "rolling back failed") || errors.Is(err, pgx.ErrTxClosed) {
		t.Errorf("a failed commit also reports a failed rollback: %v", err)
	}
}

// A rollback that could not be sent is still reported beside the error that
// caused it.
func TestAFailedRollbackIsReported(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	sentinel := errors.New("refused")
	err := d.App.WithRLS(ctx, db.Nobody, func(tx pgx.Tx) error {
		// Ends this very session, so the rollback has no connection.
		if _, err := tx.Exec(ctx, `SELECT pg_terminate_backend(pg_backend_pid())`); err == nil {
			t.Error("the session survived pg_terminate_backend")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "rolling back failed") {
		t.Errorf("want the original error and the failed rollback, got %v", err)
	}
}

func TestPostgresErrorsAreClassified(t *testing.T) {
	t.Parallel()
	d := testdb.New(t)
	ctx := context.Background()
	user := d.CreateUser(t, testdb.UserOpts{})
	other := d.CreateUser(t, testdb.UserOpts{})
	public := d.CreateCompetition(t, testdb.CompetitionOpts{})
	prop := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})
	_, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &public.ID})

	as := func(actor db.Actor, sql string, args ...any) error {
		return d.App.WithRLS(ctx, actor, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}

	t.Run("unique", func(t *testing.T) {
		d.SetFeatureFlag(t, "taken", &user.ID, true)
		err := as(db.Nobody, `INSERT INTO feature_flags (name, user_id, enabled) VALUES ('taken', $1, false)`, user.ID)
		if !db.IsUniqueViolation(err) {
			t.Fatalf("want unique violation, got %v", err)
		}
		if v, _ := db.AsViolation(err); v.Constraint == "" {
			t.Error("constraint name missing")
		}
	})

	t.Run("foreign key, missing parent", func(t *testing.T) {
		err := as(db.Nobody, `INSERT INTO feature_flags (name, user_id, enabled) VALUES ('x', 999999, true)`)
		if !db.IsForeignKeyViolation(err) {
			t.Fatalf("want foreign-key violation, got %v", err)
		}
	})

	t.Run("foreign key, still referenced", func(t *testing.T) {
		// Props do not cascade from their competition. (app_user may not
		// delete users at all, which this test used before.)
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		err := as(db.User(admin.ID), `DELETE FROM competitions WHERE id = $1`, public.ID)
		if !db.IsForeignKeyViolation(err) {
			t.Fatalf("want foreign-key violation, got %v", err)
		}
	})

	t.Run("check, with constraint name", func(t *testing.T) {
		// SURPRISE in the old suite: a private competition inserted without
		// explicit NULL dates gets the epoch default and violates this CHECK.
		err := as(db.User(user.ID), `INSERT INTO competitions (name, is_private, created_by_user_id) VALUES ('p', true, $1)`, user.ID)
		constraint, ok := db.IsCheckViolation(err)
		if !ok || constraint != "private_competitions_no_dates" {
			t.Fatalf("want CHECK private_competitions_no_dates, got %q / %v", constraint, err)
		}
	})

	t.Run("RLS refusal on insert", func(t *testing.T) {
		// A forecast for somebody else fails the policy's WITH CHECK.
		err := as(db.User(user.ID), `INSERT INTO forecasts (user_id, prop_id, forecast) VALUES ($1, $2, 0.5)`, other.ID, prop.ID)
		if !db.IsRLSRefusal(err) {
			t.Fatalf("want RLS refusal, got %v", err)
		}
		if !strings.Contains(err.Error(), "row-level security") {
			t.Errorf("unexpected message: %v", err)
		}
	})

	t.Run("RLS hiding a row from UPDATE is not an error", func(t *testing.T) {
		var affected int64
		err := d.App.WithRLS(ctx, db.User(other.ID), func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE props SET text = 'hijacked' WHERE id = $1`, prop.ID)
			affected = tag.RowsAffected()
			return err
		})
		if err != nil || affected != 0 {
			t.Fatalf("want zero rows and no error, got %d rows, %v", affected, err)
		}
	})

	t.Run("trigger exception, with message", func(t *testing.T) {
		// app_user may not write props.kind at all, so the kind trigger is
		// out of reach; the members trigger refuses a public competition.
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		err := as(db.User(admin.ID), `INSERT INTO competition_members (competition_id, user_id, role) VALUES ($1, $2, 'forecaster')`, public.ID, other.ID)
		message, ok := db.IsTriggerException(err)
		if !ok || message != "Cannot add members to public competitions" {
			t.Fatalf("want the members trigger's message, got %q / %v", message, err)
		}
	})

	t.Run("deferred constraint surfaces at commit", func(t *testing.T) {
		// Two options with one label: legal mid-transaction, refused at
		// commit, and still classifiable through WithRLS's wrapping.
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		ranToEnd := false
		err := d.App.WithRLS(ctx, db.User(admin.ID), func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE prop_options SET text = 'A' WHERE id = $1`, options[1].ID); err != nil {
				return err
			}
			ranToEnd = true
			return nil
		})
		if !ranToEnd {
			t.Fatalf("the statement itself should succeed; failed early with %v", err)
		}
		if !db.IsUniqueViolation(err) {
			t.Fatalf("want a unique violation at commit, got %v", err)
		}
	})
}
