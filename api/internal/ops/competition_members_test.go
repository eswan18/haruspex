package ops_test

import (
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// privateRunBy is a private competition with adminUser as its admin member.
func privateRunBy(t *testing.T, d *testdb.DB, adminUser testdb.User) testdb.Competition {
	t.Helper()
	competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, competition.ID, adminUser.ID, testdb.RoleAdmin)
	return competition
}

func forecaster(userID int64) ops.MemberAdd {
	return ops.MemberAdd{UserID: userID, Role: ops.RoleForecaster}
}

// The first describe block of competition-members.container.test.ts: the
// real notifier, the real preference table, a recording publisher.
func TestAddCompetitionMemberByIdAgainstTheDatabase(t *testing.T) {
	d := testdb.New(t)
	notifier, published := opstest.RealNotifier(d)
	svc := opstest.NewWithNotifier(t, d, notifier).Svc

	t.Run("emails a new member who has never chosen", func(t *testing.T) {
		published.Reset()
		admin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)

		added, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		svc.Wait()

		if added.UserID != newcomer.ID || added.CompetitionID != competition.ID || added.Role != ops.RoleForecaster || added.ID == 0 ||
			added.CreatedAt.IsZero() || added.CreatedAt.Location() != time.UTC {
			t.Errorf("returned row = %+v", added)
		}
		if roleOf(t, d, competition.ID, newcomer.ID) != "forecaster" {
			t.Error("no membership row was written")
		}
		events := published.Events()
		if len(events) != 1 {
			t.Fatalf("published %d events, want 1", len(events))
		}
		ev := events[0]
		if ev.EventType != notify.MemberAdded || ev.Source != "haruspex" || len(ev.Notify) != 1 {
			t.Fatalf("event = %+v", ev)
		}
		target := ev.Notify[0]
		if target.Email != newcomer.Email || target.Name != newcomer.Name {
			t.Errorf("notify = %+v, want the newcomer", target)
		}
		// Their own token: one reader, one notification.
		ownToken := "t=" + itoa(newcomer.ID) + "%3Acompetition.member_added%3A"
		if !strings.Contains(target.UnsubscribeURL, ownToken) || !strings.Contains(target.UnsubscribePostURL, "/api/unsubscribe?t=") {
			t.Errorf("unsubscribe links = %q, %q", target.UnsubscribeURL, target.UnsubscribePostURL)
		}
		// The footer's way back to the setting that silences this.
		if ev.ManageLink != opstest.BaseURL+"/account" || ev.NotifyLink != opstest.BaseURL+"/competitions/"+itoa(competition.ID) {
			t.Errorf("links = %q, %q", ev.ManageLink, ev.NotifyLink)
		}
	})

	t.Run("still adds a member who turned this mail off, and sends nothing", func(t *testing.T) {
		published.Reset()
		admin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.SetNotificationPreference(t, newcomer.ID, "competition.member_added", false)

		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(newcomer.ID))
		// The membership is the point; the email is a courtesy they declined.
		wantOK(t, err)
		svc.Wait()
		if roleOf(t, d, competition.ID, newcomer.ID) != "forecaster" {
			t.Error("no membership row was written")
		}
		if n := len(published.Events()); n != 0 {
			t.Errorf("published %d events, want none", n)
		}
	})

	t.Run("a publisher that fails does not fail the add", func(t *testing.T) {
		published.Reset()
		published.Err = errors.New("pubsub is down")
		defer func() { published.Err = nil }()
		admin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)

		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		svc.Wait()
		if roleOf(t, d, competition.ID, newcomer.ID) != "forecaster" {
			t.Error("no membership row was written")
		}
	})
}

// Who is told, seen through the fake notifier.
func TestAddCompetitionMemberNotifies(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("tells the notifier about the added user and the competition, once, after the commit", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)

		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		svc.Wait()

		calls := env.Notifier.MemberAddedCalls()
		if len(calls) != 1 {
			t.Fatalf("MemberAdded called %d times, want 1", len(calls))
		}
		got := calls[0]
		if got.Added != (notify.Recipient{ID: newcomer.ID, Email: newcomer.Email, Name: newcomer.Name}) {
			t.Errorf("Added = %+v, want the newcomer (never the admin who added them)", got.Added)
		}
		if got.Competition.ID != competition.ID || got.Competition.Name != competition.Name || !got.Competition.Private {
			t.Errorf("Competition = %+v", got.Competition)
		}
	})

	t.Run("a notifier that panics does not fail the add", func(t *testing.T) {
		env.Notifier.Panic = true
		defer func() { env.Notifier.Panic = false }()
		admin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)

		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		svc.Wait()
		if roleOf(t, d, competition.ID, newcomer.ID) != "forecaster" {
			t.Error("no membership row was written")
		}
	})

	t.Run("a refused add tells nobody", func(t *testing.T) {
		before := len(env.Notifier.MemberAddedCalls())
		admin := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)

		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(member.ID))
		opstest.WantError(t, err, ops.CodeValidation, "User is already a member of this competition")
		svc.Wait()
		if got := len(env.Notifier.MemberAddedCalls()); got != before {
			t.Errorf("MemberAdded was called for a refused add")
		}
	})
}

func itoa(n int64) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{digits[n%10]}, b...)
	}
	return string(b)
}

func TestGetCompetitionMembers(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	emails := func(rows []ops.VCompetitionMember) []string {
		var out []string
		for _, m := range rows {
			if m.UserEmail == nil {
				out = append(out, "<null>")
			} else {
				out = append(out, *m.UserEmail)
			}
		}
		return out
	}

	t.Run("gives a competition admin the roster, admins first, with emails", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{Name: "Zed Admin"})
		alice := d.CreateUser(t, testdb.UserOpts{Name: "Alice"})
		bob := d.CreateUser(t, testdb.UserOpts{Name: "Bob"})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, bob.ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, admin.ID, testdb.RoleAdmin)
		d.AddMember(t, competition.ID, alice.ID, testdb.RoleForecaster)

		rows, err := svc.ListCompetitionMembers(ctx, caller(admin), competition.ID)
		wantOK(t, err)
		var got []string
		for _, m := range rows {
			got = append(got, m.UserName+"/"+string(m.Role))
		}
		if strings.Join(got, ",") != "Zed Admin/admin,Alice/forecaster,Bob/forecaster" {
			t.Errorf("roster = %v", got)
		}
		if strings.Join(emails(rows), ",") != strings.Join([]string{admin.Email, alice.Email, bob.Email}, ",") {
			t.Errorf("emails = %v", emails(rows))
		}
		first := rows[0]
		if first.CompetitionID != competition.ID || first.CompetitionName != competition.Name || !first.CompetitionIsPrivate ||
			first.UserID != admin.ID || first.MembershipID == 0 || first.MembershipCreatedAt.Location() != time.UTC {
			t.Errorf("row = %+v", first)
		}
	})

	t.Run("gives a forecaster the roster with every email withheld", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)

		rows, err := svc.ListCompetitionMembers(ctx, caller(member), competition.ID)
		wantOK(t, err)
		got := []int64{}
		for _, m := range rows {
			got = append(got, m.UserID)
			if m.UserEmail != nil {
				t.Errorf("user %d's email was not withheld", m.UserID)
			}
		}
		sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
		if len(got) != 2 || got[0] != min(admin.ID, member.ID) || got[1] != max(admin.ID, member.ID) {
			t.Errorf("roster user ids = %v", got)
		}
	})

	t.Run("gives a site admin who is not a member the emails", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)

		rows, err := svc.ListCompetitionMembers(ctx, caller(siteAdmin), competition.ID)
		wantOK(t, err)
		if got := emails(rows); len(got) != 1 || got[0] != member.Email {
			t.Errorf("emails = %v", got)
		}
	})

	wantEmpty := func(t *testing.T, rows []ops.VCompetitionMember, err error) {
		t.Helper()
		wantOK(t, err)
		if rows == nil || len(rows) != 0 {
			t.Errorf("roster = %#v, want an empty non-nil list", rows)
		}
	}

	t.Run("returns an empty roster to a signed-in non-member of a private competition", func(t *testing.T) {
		competition := privateRunBy(t, d, d.CreateUser(t, testdb.UserOpts{}))
		rows, err := svc.ListCompetitionMembers(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID)
		wantEmpty(t, rows, err)
	})

	t.Run("returns an empty roster to a signed-out caller for a private competition", func(t *testing.T) {
		competition := privateRunBy(t, d, d.CreateUser(t, testdb.UserOpts{}))
		rows, err := svc.ListCompetitionMembers(ctx, nil, competition.ID)
		wantEmpty(t, rows, err)
	})

	t.Run("returns an empty roster for a competition nobody has joined", func(t *testing.T) {
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		rows, err := svc.ListCompetitionMembers(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID)
		wantEmpty(t, rows, err)
	})

	t.Run("returns an empty roster for an id that does not exist and for a public competition", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		rows, err := svc.ListCompetitionMembers(ctx, caller(siteAdmin), missingID)
		wantEmpty(t, rows, err)
		rows, err = svc.ListCompetitionMembers(ctx, caller(siteAdmin), d.CreateCompetition(t, testdb.CompetitionOpts{}).ID)
		wantEmpty(t, rows, err)
	})

	// tests/integration/user-actions-rls.integration.test.ts, "the members
	// roster of a private competition".
	t.Run("withholds every member's email from a forecaster", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		comp := privateRunBy(t, d, compAdmin)
		d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
		rows, err := svc.ListCompetitionMembers(ctx, caller(member), comp.ID)
		wantOK(t, err)
		if got := emails(rows); strings.Join(got, ",") != "<null>,<null>" {
			t.Errorf("emails = %v", got)
		}
	})

	t.Run("gives a competition admin every member's email", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		comp := privateRunBy(t, d, compAdmin)
		d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
		rows, err := svc.ListCompetitionMembers(ctx, caller(compAdmin), comp.ID)
		wantOK(t, err)
		got := emails(rows)
		sort.Strings(got)
		want := []string{compAdmin.Email, member.Email}
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("emails = %v, want %v", got, want)
		}
	})
}

func TestGetCurrentUserRole(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	role := func(t *testing.T, c *ops.Caller, competitionID int64) string {
		t.Helper()
		r, err := svc.GetCurrentUserRole(ctx, c, competitionID)
		wantOK(t, err)
		if r == nil {
			return "<null>"
		}
		return string(*r)
	}

	t.Run("returns admin for an admin", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, competition.ID, user.ID, testdb.RoleAdmin)
		if got := role(t, caller(user), competition.ID); got != "admin" {
			t.Errorf("role = %s", got)
		}
	})
	t.Run("returns forecaster for a forecaster", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, competition.ID, user.ID, testdb.RoleForecaster)
		if got := role(t, caller(user), competition.ID); got != "forecaster" {
			t.Errorf("role = %s", got)
		}
	})
	t.Run("returns null for a non-member", func(t *testing.T) {
		if got := role(t, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID); got != "<null>" {
			t.Errorf("role = %s", got)
		}
	})
	t.Run("returns null when signed out", func(t *testing.T) {
		if got := role(t, nil, competition.ID); got != "<null>" {
			t.Errorf("role = %s", got)
		}
	})
	t.Run("returns null for a site admin who is not a member, and in a public competition", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		if got := role(t, caller(siteAdmin), competition.ID); got != "<null>" {
			t.Errorf("private: role = %s", got)
		}
		if got := role(t, caller(siteAdmin), d.CreateCompetition(t, testdb.CompetitionOpts{}).ID); got != "<null>" {
			t.Errorf("public: role = %s", got)
		}
	})
}

func TestRemoveCompetitionMember(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := func() testdb.User { return d.CreateUser(t, testdb.UserOpts{}) }

	t.Run("lets an admin remove a forecaster, and the row is gone", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		wantOK(t, svc.RemoveCompetitionMember(ctx, caller(admin), competition.ID, member.ID))
		if roleOf(t, d, competition.ID, member.ID) != "" || roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Errorf("members = %v", membersOf(t, d, competition.ID))
		}
	})

	t.Run("refuses a forecaster, and the row is kept", func(t *testing.T) {
		admin, member, other := user(), user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, other.ID, testdb.RoleForecaster)
		err := svc.RemoveCompetitionMember(ctx, caller(member), competition.ID, other.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can remove members")
		if roleOf(t, d, competition.ID, other.ID) != "forecaster" {
			t.Error("the row went")
		}
	})

	t.Run("refuses a non-member, and the row is kept", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		err := svc.RemoveCompetitionMember(ctx, caller(user()), competition.ID, admin.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can remove members")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the row went")
		}
	})

	t.Run("refuses a signed-out caller, and the row is kept", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		err := svc.RemoveCompetitionMember(ctx, nil, competition.ID, admin.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the row went")
		}
	})

	t.Run("refuses to remove the last admin when they remove themselves", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.RemoveCompetitionMember(ctx, caller(admin), competition.ID, admin.ID)
		opstest.WantError(t, err, ops.CodeValidation, "Cannot remove the last admin from a competition")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the row went")
		}
	})

	t.Run("a deactivated admin does not count as one who remains", func(t *testing.T) {
		admin, gone := user(), d.CreateUser(t, testdb.UserOpts{Deactivated: true})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, gone.ID, testdb.RoleAdmin)
		err := svc.RemoveCompetitionMember(ctx, caller(admin), competition.ID, admin.ID)
		opstest.WantError(t, err, ops.CodeValidation, "Cannot remove the last admin from a competition")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the row went")
		}
	})

	t.Run("lets an admin remove themselves when another admin remains", func(t *testing.T) {
		first, second := user(), user()
		competition := privateRunBy(t, d, first)
		d.AddMember(t, competition.ID, second.ID, testdb.RoleAdmin)
		wantOK(t, svc.RemoveCompetitionMember(ctx, caller(first), competition.ID, first.ID))
		if roleOf(t, d, competition.ID, first.ID) != "" || roleOf(t, d, competition.ID, second.ID) != "admin" {
			t.Errorf("members = %v", membersOf(t, d, competition.ID))
		}
	})

	t.Run("SURPRISE: an admin can remove another admin, even the only other one, leaving themselves as sole admin", func(t *testing.T) {
		first, second := user(), user()
		competition := privateRunBy(t, d, first)
		d.AddMember(t, competition.ID, second.ID, testdb.RoleAdmin)
		wantOK(t, svc.RemoveCompetitionMember(ctx, caller(first), competition.ID, second.ID))
		if roleOf(t, d, competition.ID, second.ID) != "" {
			t.Error("the other admin is still a member")
		}
		if roleOf(t, d, competition.ID, first.ID) != "admin" {
			t.Error("the remover is no longer the admin")
		}
	})

	t.Run("reports NOT_FOUND for someone who is not a member", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		err := svc.RemoveCompetitionMember(ctx, caller(admin), competition.ID, user().ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Member not found in this competition")
	})

	t.Run("refuses a site admin who is not a member-admin, and the row is kept", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.RemoveCompetitionMember(ctx, caller(d.CreateAdminUser(t, testdb.UserOpts{})), competition.ID, member.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can remove members")
		if roleOf(t, d, competition.ID, member.ID) != "forecaster" {
			t.Error("the row went")
		}
	})
}

func TestUpdateMemberRole(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := func() testdb.User { return d.CreateUser(t, testdb.UserOpts{}) }
	to := func(role ops.CompetitionRole) ops.MemberRoleUpdate { return ops.MemberRoleUpdate{Role: role} }

	t.Run("lets an admin promote a forecaster, and the row changes", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		stamp := time.Date(2031, 2, 3, 4, 5, 6, 0, time.UTC)
		env.Clock.Set(stamp)
		wantOK(t, svc.UpdateMemberRole(ctx, caller(admin), competition.ID, member.ID, to(ops.RoleAdmin)))
		if roleOf(t, d, competition.ID, member.ID) != "admin" {
			t.Error("the role did not change")
		}
		var updatedAt time.Time
		if err := d.Owner.QueryRow(ctx, `SELECT updated_at FROM competition_members WHERE competition_id = $1 AND user_id = $2`,
			competition.ID, member.ID).Scan(&updatedAt); err != nil || !updatedAt.Equal(stamp) {
			t.Errorf("updated_at = %v (%v), want the application clock's %v", updatedAt, err, stamp)
		}
	})

	t.Run("lets an admin demote another admin when two exist", func(t *testing.T) {
		first, second := user(), user()
		competition := privateRunBy(t, d, first)
		d.AddMember(t, competition.ID, second.ID, testdb.RoleAdmin)
		wantOK(t, svc.UpdateMemberRole(ctx, caller(first), competition.ID, second.ID, to(ops.RoleForecaster)))
		if roleOf(t, d, competition.ID, second.ID) != "forecaster" || roleOf(t, d, competition.ID, first.ID) != "admin" {
			t.Errorf("members = %v", membersOf(t, d, competition.ID))
		}
	})

	t.Run("refuses a forecaster, and the role is unchanged", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.UpdateMemberRole(ctx, caller(member), competition.ID, member.ID, to(ops.RoleAdmin))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can update roles")
		if roleOf(t, d, competition.ID, member.ID) != "forecaster" {
			t.Error("the role changed")
		}
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		err := svc.UpdateMemberRole(ctx, nil, competition.ID, admin.ID, to(ops.RoleForecaster))
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the role changed")
		}
	})

	t.Run("refuses to demote the last admin, and the role is kept", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.UpdateMemberRole(ctx, caller(admin), competition.ID, admin.ID, to(ops.RoleForecaster))
		opstest.WantError(t, err, ops.CodeValidation, "Cannot demote the last admin")
		if roleOf(t, d, competition.ID, admin.ID) != "admin" {
			t.Error("the role changed")
		}
	})

	t.Run("a deactivated admin does not count as one who is left, but can be demoted", func(t *testing.T) {
		admin, gone := user(), d.CreateUser(t, testdb.UserOpts{Deactivated: true})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, gone.ID, testdb.RoleAdmin)
		err := svc.UpdateMemberRole(ctx, caller(admin), competition.ID, admin.ID, to(ops.RoleForecaster))
		opstest.WantError(t, err, ops.CodeValidation, "Cannot demote the last admin")
		wantOK(t, svc.UpdateMemberRole(ctx, caller(admin), competition.ID, gone.ID, to(ops.RoleForecaster)))
		if roleOf(t, d, competition.ID, admin.ID) != "admin" || roleOf(t, d, competition.ID, gone.ID) != "forecaster" {
			t.Errorf("members = %v", membersOf(t, d, competition.ID))
		}
	})

	t.Run("reports NOT_FOUND for someone who is not a member", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		err := svc.UpdateMemberRole(ctx, caller(admin), competition.ID, user().ID, to(ops.RoleAdmin))
		opstest.WantError(t, err, ops.CodeNotFound, "Member not found in this competition")
	})

	t.Run("a role outside the enum is refused by the database, and the role is kept", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.UpdateMemberRole(ctx, caller(admin), competition.ID, member.ID, to("owner"))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update role")
		if roleOf(t, d, competition.ID, member.ID) != "forecaster" {
			t.Error("the role changed")
		}
	})

	t.Run("refuses a site admin who is not a member-admin", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		err := svc.UpdateMemberRole(ctx, caller(d.CreateAdminUser(t, testdb.UserOpts{})), competition.ID, member.ID, to(ops.RoleAdmin))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can update roles")
	})
}

func TestGetMemberCount(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("matches the membership rows", func(t *testing.T) {
		users := []testdb.User{d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})}
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		other := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, users[0].ID, testdb.RoleAdmin)
		d.AddMember(t, competition.ID, users[1].ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, users[2].ID, testdb.RoleForecaster)
		d.AddMember(t, other.ID, users[0].ID, testdb.RoleAdmin)

		if stored := len(membersOf(t, d, competition.ID)); stored != 3 {
			t.Fatalf("stored rows = %d", stored)
		}
		got, err := svc.GetMemberCount(ctx, caller(users[0]), competition.ID)
		wantOK(t, err)
		gotOther, err := svc.GetMemberCount(ctx, caller(users[0]), other.ID)
		wantOK(t, err)
		if got != 3 || gotOther != 1 {
			t.Errorf("counts = %d, %d; want 3, 1", got, gotOther)
		}
	})

	t.Run("is zero for an empty competition, even when signed out", func(t *testing.T) {
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		got, err := svc.GetMemberCount(ctx, nil, competition.ID)
		wantOK(t, err)
		if got != 0 {
			t.Errorf("count = %d", got)
		}
	})

	t.Run("is zero for someone who cannot see the roster, whatever it holds", func(t *testing.T) {
		competition := privateRunBy(t, d, d.CreateUser(t, testdb.UserOpts{}))
		for name, c := range map[string]*ops.Caller{"signed out": nil, "non-member": caller(d.CreateUser(t, testdb.UserOpts{}))} {
			got, err := svc.GetMemberCount(ctx, c, competition.ID)
			wantOK(t, err)
			if got != 0 {
				t.Errorf("%s: count = %d", name, got)
			}
		}
	})
}

func TestGetEligibleMembers(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	eligibleIDs := func(list []ops.EligibleMember) map[int64]bool {
		return ids(list, func(u ops.EligibleMember) int64 { return u.ID })
	}

	t.Run("excludes current members and deactivated users", func(t *testing.T) {
		admin := d.CreateUser(t, testdb.UserOpts{Name: "A admin"})
		member := d.CreateUser(t, testdb.UserOpts{Name: "B member"})
		eligible := d.CreateUser(t, testdb.UserOpts{Name: "C eligible", Username: testdb.Ptr("c_eligible")})
		gone := d.CreateDeactivatedUser(t, testdb.UserOpts{Name: "D deactivated"})
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)

		list, err := svc.ListEligibleMembers(ctx, caller(admin), competition.ID)
		wantOK(t, err)
		got := eligibleIDs(list)
		if !got[eligible.ID] || got[admin.ID] || got[member.ID] || got[gone.ID] {
			t.Errorf("eligible = %v", got)
		}
		for _, u := range list {
			if u.ID == eligible.ID && (u.Name != "C eligible" || u.Username == nil || *u.Username != "c_eligible") {
				t.Errorf("row = %+v", u)
			}
		}
		for i := 1; i < len(list); i++ {
			if list[i-1].Name > list[i].Name && strings.ToLower(list[i-1].Name) > strings.ToLower(list[i].Name) {
				t.Errorf("not ordered by name: %q before %q", list[i-1].Name, list[i].Name)
			}
		}
	})

	t.Run("lets a site admin who is not a member list them", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)

		list, err := svc.ListEligibleMembers(ctx, caller(siteAdmin), competition.ID)
		wantOK(t, err)
		got := eligibleIDs(list)
		if !got[siteAdmin.ID] || got[member.ID] {
			t.Errorf("eligible = %v", got)
		}
	})

	t.Run("refuses a forecaster", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		_, err := svc.ListEligibleMembers(ctx, caller(member), competition.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can view eligible members")
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		_, err := svc.ListEligibleMembers(ctx, nil, competition.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
	})
}

func TestAddCompetitionMemberByIdRefusals(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := func() testdb.User { return d.CreateUser(t, testdb.UserOpts{}) }
	noCalls := func(t *testing.T) {
		t.Helper()
		svc.Wait()
		if n := len(env.Notifier.MemberAddedCalls()); n != 0 {
			t.Errorf("the notifier was called %d times", n)
		}
	}

	t.Run("refuses a forecaster, and no row is written", func(t *testing.T) {
		admin, member, newcomer := user(), user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		_, err := svc.AddCompetitionMember(ctx, caller(member), competition.ID, forecaster(newcomer.ID))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only competition admins can add members")
		if roleOf(t, d, competition.ID, newcomer.ID) != "" {
			t.Error("a row was written")
		}
		noCalls(t)
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		competition := privateRunBy(t, d, user())
		_, err := svc.AddCompetitionMember(ctx, nil, competition.ID, forecaster(user().ID))
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
		noCalls(t)
	})

	t.Run("refuses a deactivated user, and no row is written", func(t *testing.T) {
		admin := user()
		gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		competition := privateRunBy(t, d, admin)
		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(gone.ID))
		opstest.WantError(t, err, ops.CodeNotFound, "No active user found with that ID")
		if roleOf(t, d, competition.ID, gone.ID) != "" {
			t.Error("a row was written")
		}
	})

	t.Run("refuses a user id that does not exist, and no row is written", func(t *testing.T) {
		admin := user()
		competition := privateRunBy(t, d, admin)
		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, forecaster(missingID))
		opstest.WantError(t, err, ops.CodeNotFound, "No active user found with that ID")
		if len(membersOf(t, d, competition.ID)) != 1 {
			t.Error("a row was written")
		}
	})

	t.Run("refuses someone who is already a member, leaving their role alone", func(t *testing.T) {
		admin, member := user(), user()
		competition := privateRunBy(t, d, admin)
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		_, err := svc.AddCompetitionMember(ctx, caller(admin), competition.ID, ops.MemberAdd{UserID: member.ID, Role: ops.RoleAdmin})
		opstest.WantError(t, err, ops.CodeValidation, "User is already a member of this competition")
		if roleOf(t, d, competition.ID, member.ID) != "forecaster" {
			t.Error("their role changed")
		}
	})

	t.Run("reports a generic database error when the database refuses a public competition, and sends nothing", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		newcomer := user()
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		_, err := svc.AddCompetitionMember(ctx, caller(siteAdmin), competition.ID, forecaster(newcomer.ID))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to add member")
		if len(membersOf(t, d, competition.ID)) != 0 {
			t.Error("a row was written")
		}
		noCalls(t)
	})

	t.Run("reports the same database error for a competition that does not exist and for a role outside the enum", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.AddCompetitionMember(ctx, caller(siteAdmin), missingID, forecaster(user().ID))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to add member")
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		_, err = svc.AddCompetitionMember(ctx, caller(siteAdmin), competition.ID, ops.MemberAdd{UserID: user().ID, Role: "owner"})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to add member")
		noCalls(t)
	})

	// Runs last: it is the one case here that notifies.
	t.Run("lets a site admin who is not a member add someone", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		newcomer := user()
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		_, err := svc.AddCompetitionMember(ctx, caller(siteAdmin), competition.ID, ops.MemberAdd{UserID: newcomer.ID, Role: ops.RoleAdmin})
		wantOK(t, err)
		if roleOf(t, d, competition.ID, newcomer.ID) != "admin" {
			t.Error("no admin row was written")
		}
	})
}

// tests/integration/user-actions-rls.integration.test.ts, "an admin of a
// private competition who is not a site admin".
func TestCompetitionAdminManagesMembers(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("adds a member, changes their role and removes them", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		comp := privateRunBy(t, d, compAdmin)

		_, err := svc.AddCompetitionMember(ctx, caller(compAdmin), comp.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		wantOK(t, svc.UpdateMemberRole(ctx, caller(compAdmin), comp.ID, newcomer.ID, ops.MemberRoleUpdate{Role: ops.RoleAdmin}))
		if roleOf(t, d, comp.ID, newcomer.ID) != "admin" {
			t.Error("the role did not change")
		}
		wantOK(t, svc.RemoveCompetitionMember(ctx, caller(compAdmin), comp.ID, newcomer.ID))
		if roleOf(t, d, comp.ID, newcomer.ID) != "" {
			t.Error("the member was not removed")
		}
	})
}
