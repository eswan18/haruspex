package testdb

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Helpers for tests whose answers depend on when rows were made: the admin
// statistics count by created_at, updated_at and active day.

// backdatable lists the tables Backdate may touch; the name goes into the
// statement, so it must come from here, never from a test's data.
var backdatable = map[string]bool{
	"users": true, "forecasts": true, "competitions": true, "props": true, "suggested_props": true,
}

// Backdate sets a row's created_at, and its updated_at when updatedAt is not
// nil. The set_updated_at trigger stamps now() over any updated_at written
// to most tables, so the update runs with triggers off (session replication
// role "replica", which the owner, a superuser, may set) in its own
// transaction.
func (d *DB) Backdate(t testing.TB, table string, id int64, createdAt time.Time, updatedAt *time.Time) {
	t.Helper()
	if !backdatable[table] {
		t.Fatalf("testdb: Backdate does not know table %q", table)
	}
	ctx, cancel := seedCtx()
	defer cancel()
	err := pgx.BeginFunc(ctx, d.Owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
			return err
		}
		if updatedAt == nil {
			_, err := tx.Exec(ctx, `UPDATE `+table+` SET created_at = $1 WHERE id = $2`, createdAt, id)
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET created_at = $1, updated_at = $2 WHERE id = $3`, createdAt, *updatedAt, id)
		return err
	})
	if err != nil {
		t.Fatalf("testdb: backdating %s %d: %v", table, id, err)
	}
}

// AddActiveDay records that a user was active on day ("YYYY-MM-DD", a UTC
// calendar day), as the active-day recorder would. A second call for the
// same day changes nothing.
func (d *DB) AddActiveDay(t testing.TB, userID int64, day string) {
	t.Helper()
	ctx, cancel := seedCtx()
	defer cancel()
	if _, err := d.Owner.Exec(ctx,
		`INSERT INTO user_active_days (user_id, day) VALUES ($1, $2::date) ON CONFLICT DO NOTHING`, userID, day); err != nil {
		t.Fatalf("testdb: recording an active day: %v", err)
	}
}
