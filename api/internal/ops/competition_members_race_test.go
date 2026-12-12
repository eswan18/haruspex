package ops_test

import (
	"sync"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The last-admin guard (E12, E13) reads the competition's admins and then
// writes. Two admins of a two-admin competition acting at once must not both
// get past the read: that would leave a private competition with no admin
// and nobody able to manage it. DECISIONS.md, 84.

// raceTwo runs a and b at the same time, each in its own transaction on the
// App pool, and returns their answers. While they start, a transaction of
// the owner holds every membership row of the competition FOR UPDATE, so an
// operation that reaches its write (a DELETE or UPDATE of one of those rows)
// waits there, having already done every read before it. Once both
// operations are waiting on a lock, the owner lets go. Without a lock of the
// operations' own, both are waiting at their write, both having counted two
// admins; with one, the second waits for it before reading anything.
func raceTwo(t *testing.T, d *testdb.DB, competitionID int64, a, b func() error) (string, string) {
	t.Helper()
	tx, err := d.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM competition_members WHERE competition_id = $1 FOR UPDATE`, competitionID); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() { defer wg.Done(); errA = a() }()
	go func() { defer wg.Done(); errB = b() }()

	deadline := time.Now().Add(15 * time.Second)
	for {
		var waiting int
		if err := d.Owner.QueryRow(ctx,
			`SELECT count(*) FROM pg_stat_activity
			 WHERE datname = current_database() AND usename = 'app_user' AND wait_event_type = 'Lock'`,
		).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting == 2 {
			break
		}
		if time.Now().After(deadline) {
			_ = tx.Rollback(ctx)
			wg.Wait()
			t.Fatalf("the two operations never both waited on a lock (%d waiting); answers %q, %q", waiting, outcome("", errA), outcome("", errB))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	return outcome("", errA), outcome("", errB)
}

func TestLastAdminGuardHoldsWhenTwoAdminsActAtOnce(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	const (
		lastRemove = "VALIDATION_ERROR: Cannot remove the last admin from a competition"
		lastDemote = "VALIDATION_ERROR: Cannot demote the last admin"
		notRemover = "UNAUTHORIZED: Only competition admins can remove members"
		notUpdater = "UNAUTHORIZED: Only competition admins can update roles"
	)
	forecasterRole := ops.MemberRoleUpdate{Role: ops.RoleForecaster}

	type act func(competitionID int64, actor, other testdb.User) error
	removeSelf := func(c int64, actor, _ testdb.User) error {
		return svc.RemoveCompetitionMember(ctx, caller(actor), c, actor.ID)
	}
	demoteSelf := func(c int64, actor, _ testdb.User) error {
		return svc.UpdateMemberRole(ctx, caller(actor), c, actor.ID, forecasterRole)
	}
	removeOther := func(c int64, actor, other testdb.User) error {
		return svc.RemoveCompetitionMember(ctx, caller(actor), c, other.ID)
	}
	demoteOther := func(c int64, actor, other testdb.User) error {
		return svc.UpdateMemberRole(ctx, caller(actor), c, other.ID, forecasterRole)
	}

	for _, tc := range []struct {
		name         string
		first, other act
		// The loser's answer when the first act, then the other, wins.
		ifFirstWins, ifOtherWins string
	}{
		{"both leave", removeSelf, removeSelf, lastRemove, lastRemove},
		{"both step down", demoteSelf, demoteSelf, lastDemote, lastDemote},
		{"one leaves, one steps down", removeSelf, demoteSelf, lastDemote, lastRemove},
		// Removing or demoting another admin has no count to check (the
		// actor stays an admin), but each takes the other's authority away:
		// whoever goes second is no longer an admin.
		{"each removes the other", removeOther, removeOther, notRemover, notRemover},
		{"each demotes the other", demoteOther, demoteOther, notUpdater, notUpdater},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})
			competition := privateRunBy(t, d, first)
			d.AddMember(t, competition.ID, second.ID, testdb.RoleAdmin)

			a, b := raceTwo(t, d, competition.ID,
				func() error { return tc.first(competition.ID, first, second) },
				func() error { return tc.other(competition.ID, second, first) })

			switch {
			case a == "ok" && b == tc.ifFirstWins, b == "ok" && a == tc.ifOtherWins:
			default:
				t.Errorf("answers %q and %q; want exactly one ok and the other refused", a, b)
			}
			admins := 0
			for _, m := range membersOf(t, d, competition.ID) {
				if m.Role == "admin" {
					admins++
				}
			}
			if admins != 1 {
				t.Errorf("%d admins left (members %+v), want 1", admins, membersOf(t, d, competition.ID))
			}
		})
	}
}
