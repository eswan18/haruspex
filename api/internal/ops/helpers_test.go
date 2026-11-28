package ops_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// These tests port lib/db_actions/*.container.test.ts and the cases of
// tests/integration that touch the same operations, under the old names.
// Each top-level test has its own database; the operation under test runs
// through DB.App (app_user, row-level security in force) and rows are seeded
// and checked through DB.Owner, which row-level security does not filter.

const day = 24 * time.Hour

// missingID is an id no row has (the old tests used the same one).
const missingID int64 = 2147483000

var ctx = context.Background()

// caller is short for opstest.Caller.
func caller(u testdb.User) *ops.Caller { return opstest.Caller(u) }

// at returns now+d as Postgres will store it (microseconds, UTC).
func at(d time.Duration) time.Time { return time.Now().Add(d).UTC().Truncate(time.Microsecond) }

func wantOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

type competitionRow struct {
	ID              int64
	Name            string
	IsPrivate       bool
	Open, Close     *time.Time
	End             *time.Time
	CreatedByUserID *int64
}

func scanCompetitionRow(row pgx.Row) (*competitionRow, error) {
	var c competitionRow
	err := row.Scan(&c.ID, &c.Name, &c.IsPrivate, &c.Open, &c.Close, &c.End, &c.CreatedByUserID)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &c, err
}

const competitionRowSQL = `SELECT id, name, is_private, forecasts_open_date, forecasts_close_date, end_date, created_by_user_id FROM competitions`

// competitionByID reads a competition through the owner connection; nil when
// it is gone.
func competitionByID(t *testing.T, d *testdb.DB, id int64) *competitionRow {
	t.Helper()
	c, err := scanCompetitionRow(d.Owner.QueryRow(ctx, competitionRowSQL+` WHERE id = $1`, id))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// competitionByName finds the row an operation created, by its unique name.
func competitionByName(t *testing.T, d *testdb.DB, name string) *competitionRow {
	t.Helper()
	c, err := scanCompetitionRow(d.Owner.QueryRow(ctx, competitionRowSQL+` WHERE name = $1`, name))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type memberRow struct {
	UserID int64
	Role   string
}

func membersOf(t *testing.T, d *testdb.DB, competitionID int64) []memberRow {
	t.Helper()
	rows, err := d.Owner.Query(ctx, `SELECT user_id, role FROM competition_members WHERE competition_id = $1 ORDER BY id`, competitionID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[memberRow])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// roleOf is a member's stored role, "" when they are not a member.
func roleOf(t *testing.T, d *testdb.DB, competitionID, userID int64) string {
	t.Helper()
	for _, m := range membersOf(t, d, competitionID) {
		if m.UserID == userID {
			return m.Role
		}
	}
	return ""
}

func sameTime(a *time.Time, b time.Time) bool { return a != nil && a.Equal(b) }

func uniqueName(label string) string {
	return label + " " + time.Now().Format("150405.000000000")
}
