package ops_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The admin Stats page (E35). Ports lib/admin-stats.container.test.ts under
// its old names, read the way the page reads them (as an admin, through
// app_user, row-level security in force), with the same pinned clock: 2099,
// so every dated row is the test's own. Each port gets its own database, so
// where the old test compared a before and an after (its database was shared
// with other files) the totals here are exact as well.
//
// The last test is a whole fixture with every figure computed by hand.

// asNow is the old NOW, a Wednesday.
var asNow = time.Date(2099, 6, 17, 12, 0, 0, 0, time.UTC)

func asAt(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

// asEnv is a fresh database with the clock at asNow.
func asEnv(t *testing.T) *opstest.Env {
	t.Helper()
	env := opstest.New(t)
	env.Clock.Set(asNow)
	return env
}

func asLoad(t *testing.T, env *opstest.Env, admin testdb.User) *ops.AdminStats {
	t.Helper()
	stats, err := env.Svc.GetAdminStats(ctx, caller(admin))
	wantOK(t, err)
	return stats
}

func asPeriod(t *testing.T, got ops.PeriodCount, start string, count int64) {
	t.Helper()
	if !got.Start.Equal(asAt(start)) || got.Count != count {
		t.Errorf("period = %s %d, want %s %d", got.Start.Format(time.RFC3339), got.Count, start, count)
	}
	if got.Start.Location() != time.UTC {
		t.Errorf("period start %v is not UTC", got.Start)
	}
}

func asRow(stats *ops.AdminStats, id int64) *ops.CompetitionStats {
	for i := range stats.Competitions.Rows {
		if stats.Competitions.Rows[i].ID == id {
			return &stats.Competitions.Rows[i]
		}
	}
	return nil
}

func asOff(stats *ops.AdminStats, typ string) int64 {
	for _, n := range stats.Notifications {
		if string(n.Type) == typ {
			return n.Off
		}
	}
	return -1
}

func i64(v int64) *int64     { return &v }
func f64(v float64) *float64 { return &v }

func asCompetition(t *testing.T, d *testdb.DB, open, closeDate, end string) testdb.Competition {
	t.Helper()
	return d.CreateCompetition(t, testdb.CompetitionOpts{
		ForecastsOpenDate: asAt(open), ForecastsCloseDate: asAt(closeDate), EndDate: asAt(end),
	})
}

func TestLoadAdminStats(t *testing.T) {
	t.Run("counts sign-ups by UTC month, this month and last", func(t *testing.T) {
		env := asEnv(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		for _, created := range []string{
			"2099-06-01T00:00:00Z", // juneA
			"2099-05-31T23:59:59Z", // mayA
			"2099-05-01T00:00:00Z", // mayB
			"2098-07-15T00:00:00Z", // firstMonth
			"2098-06-30T23:59:59Z", // tooOld
		} {
			u := d.CreateUser(t, testdb.UserOpts{})
			d.Backdate(t, "users", u.ID, asAt(created), nil)
		}
		stats := asLoad(t, env, admin)
		if stats.Users.NewThisMonth != 1 || stats.Users.NewLastMonth != 2 {
			t.Errorf("users = %+v", stats.Users)
		}
		if len(stats.SignupsByMonth) != 12 {
			t.Fatalf("signups_by_month has %d entries", len(stats.SignupsByMonth))
		}
		asPeriod(t, stats.SignupsByMonth[0], "2098-07-01T00:00:00Z", 1)
		asPeriod(t, stats.SignupsByMonth[10], "2099-05-01T00:00:00Z", 2)
		asPeriod(t, stats.SignupsByMonth[11], "2099-06-01T00:00:00Z", 1)
	})

	t.Run("counts distinct forecasters by UTC week, by creation or last change", func(t *testing.T) {
		env := asEnv(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		a := d.CreateUser(t, testdb.UserOpts{})
		b := d.CreateUser(t, testdb.UserOpts{})
		p1, p2, p3 := d.CreateProp(t, testdb.PropOpts{}), d.CreateProp(t, testdb.PropOpts{}), d.CreateProp(t, testdb.PropOpts{})
		// a: two forecasts made this week. b: one made long ago, changed this week.
		f1, f2, f3 := d.CreateForecast(t, a.ID, p1.ID, 0.5), d.CreateForecast(t, a.ID, p2.ID, 0.5), d.CreateForecast(t, b.ID, p3.ID, 0.5)
		thisWeek := asAt("2099-06-16T09:00:00Z")
		d.Backdate(t, "forecasts", f1.ID, thisWeek, &thisWeek)
		d.Backdate(t, "forecasts", f2.ID, thisWeek, &thisWeek)
		d.Backdate(t, "forecasts", f3.ID, asAt("2099-04-01T00:00:00Z"), &thisWeek)

		stats := asLoad(t, env, admin)
		if len(stats.ForecastersByWeek) != 12 {
			t.Fatalf("forecasters_by_week has %d entries", len(stats.ForecastersByWeek))
		}
		// Weeks start on Monday 00:00 UTC.
		asPeriod(t, stats.ForecastersByWeek[11], "2099-06-15T00:00:00Z", 2)
		if stats.ForecastersByWeek[10].Count != 0 {
			t.Errorf("last week = %+v", stats.ForecastersByWeek[10])
		}
		if stats.Forecasts.Last7Days != 2 {
			t.Errorf("forecasts.last_7_days = %d", stats.Forecasts.Last7Days)
		}
	})

	t.Run("reports each competition's members, forecasters and completeness", func(t *testing.T) {
		env := asEnv(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		m1, m2, outsider := d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})
		priv := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, priv.ID, m1.ID, testdb.RoleForecaster)
		d.AddMember(t, priv.ID, m2.ID, testdb.RoleForecaster)
		pp1, pp2 := d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{}), d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{})
		d.CreateForecast(t, m1.ID, pp1.ID, 0.5)
		d.CreateForecast(t, m1.ID, pp2.ID, 0.5)
		d.CreateForecast(t, m2.ID, pp1.ID, 0.5)
		pub := asCompetition(t, d, "2099-06-01T00:00:00Z", "2099-07-01T00:00:00Z", "2099-12-31T00:00:00Z")
		pubProp := d.CreateCompetitionProp(t, pub.ID, testdb.PropOpts{})
		d.CreateForecast(t, outsider.ID, pubProp.ID, 0.5)

		stats := asLoad(t, env, admin)
		want := ops.CompetitionStats{ID: priv.ID, Name: priv.Name, State: "open", Members: i64(2), Forecasters: 2, Props: 2, Forecasts: 3, Complete: f64(3.0 / 4)}
		if got := asRow(stats, priv.ID); got == nil || !asSameRow(*got, want) {
			t.Errorf("private row = %+v, want %+v", got, want)
		}
		want = ops.CompetitionStats{ID: pub.ID, Name: pub.Name, State: "open", Members: nil, Forecasters: 1, Props: 1, Forecasts: 1, Complete: f64(1)}
		if got := asRow(stats, pub.ID); got == nil || !asSameRow(*got, want) {
			t.Errorf("public row = %+v, want %+v", got, want)
		}
	})

	t.Run("counts opt-outs among active users, and pending suggestions", func(t *testing.T) {
		env := asEnv(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		before := asLoad(t, env, admin)

		optedOut := d.CreateUser(t, testdb.UserOpts{})
		deactivatedOptOut := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		d.SetNotificationPreference(t, optedOut.ID, "admin.announcement", false)
		d.SetNotificationPreference(t, deactivatedOptOut.ID, "admin.announcement", false)
		d.CreateSuggestedProp(t, optedOut.ID, testdb.SuggestedPropOpts{Text: "Will it rain?"})

		after := asLoad(t, env, admin)
		// The deactivated user's opt-out is not counted: they get nothing
		// anyway. The admin was created before `before`, so is in both.
		if diff := asOff(after, "admin.announcement") - asOff(before, "admin.announcement"); diff != 1 {
			t.Errorf("opt-out difference = %d", diff)
		}
		if diff := after.Users.Active - before.Users.Active; diff != 1 {
			t.Errorf("active difference = %d", diff)
		}
		if diff := after.Users.Deactivated - before.Users.Deactivated; diff != 1 {
			t.Errorf("deactivated difference = %d", diff)
		}
		if diff := after.Suggestions.Pending - before.Suggestions.Pending; diff != 1 {
			t.Errorf("pending difference = %d", diff)
		}
		// On a database of its own the totals are exact too: the seeded
		// System Admin and the admin; one opt-out.
		if after.Users.Active != 3 || after.Users.Deactivated != 1 || asOff(after, "admin.announcement") != 1 || after.Suggestions.Pending != 1 {
			t.Errorf("after = users %+v, opt-outs %+v, suggestions %+v", after.Users, after.Notifications, after.Suggestions)
		}
	})

	t.Run("counts distinct active users by UTC day, week and month", func(t *testing.T) {
		env := asEnv(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		var u [6]testdb.User
		for i := range u {
			u[i] = d.CreateUser(t, testdb.UserOpts{})
		}
		a, b, c, dd, e, gone := u[0], u[1], u[2], u[3], u[4], u[5]
		if _, err := d.Owner.Exec(ctx, `UPDATE users SET deactivated_at = now() WHERE id = $1`, gone.ID); err != nil {
			t.Fatal(err)
		}
		d.AddActiveDay(t, a.ID, "2099-06-17")    // today
		d.AddActiveDay(t, b.ID, "2099-06-17")    // today
		d.AddActiveDay(t, a.ID, "2099-06-15")    // Monday this week
		d.AddActiveDay(t, c.ID, "2099-06-11")    // last week, within 7 days
		d.AddActiveDay(t, dd.ID, "2099-05-20")   // within 30 days
		d.AddActiveDay(t, e.ID, "2099-05-18")    // exactly 30 days back: out
		d.AddActiveDay(t, gone.ID, "2099-06-01") // since deactivated

		au := asLoad(t, env, admin).ActiveUsers
		if au.Today != 2 || au.Last7Days != 3 {
			t.Errorf("today = %d, last 7 days = %d", au.Today, au.Last7Days)
		}
		// History keeps everyone who was active then; the share's numerator
		// keeps only accounts still active.
		if au.Last30Days != 5 || au.Last30DaysStillActive != 4 {
			t.Errorf("last 30 days = %d, still active = %d", au.Last30Days, au.Last30DaysStillActive)
		}
		if len(au.Daily) != 30 || len(au.Weekly) != 26 || len(au.Monthly) != 12 {
			t.Fatalf("series lengths = %d, %d, %d", len(au.Daily), len(au.Weekly), len(au.Monthly))
		}
		asPeriod(t, au.Daily[29], "2099-06-17T00:00:00Z", 2)
		asPeriod(t, au.Daily[27], "2099-06-15T00:00:00Z", 1)
		// a twice this week counts once.
		asPeriod(t, au.Weekly[25], "2099-06-15T00:00:00Z", 2)
		asPeriod(t, au.Weekly[24], "2099-06-08T00:00:00Z", 1)
		asPeriod(t, au.Monthly[11], "2099-06-01T00:00:00Z", 4)
		asPeriod(t, au.Monthly[10], "2099-05-01T00:00:00Z", 2)
		if !au.Monthly[0].Start.Equal(asAt("2098-07-01T00:00:00Z")) {
			t.Errorf("first month = %v", au.Monthly[0].Start)
		}
	})
}

// Test accounts change no figure: every one is the same before and after a
// test account does everything the page counts, bar the two things that are
// counted whoever did them (a competition prop and a suggestion).
func TestAdminStatsLeaveTestAccountsOut(t *testing.T) {
	env := asEnv(t)
	d := env.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	priv := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, priv.ID, reader.ID, testdb.RoleForecaster)
	pub := asCompetition(t, d, "2099-06-01T00:00:00Z", "2099-07-01T00:00:00Z", "2099-12-31T00:00:00Z")
	privProp, pubProp := d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{}), d.CreateCompetitionProp(t, pub.ID, testdb.PropOpts{})
	act := func(u testdb.User) {
		t.Helper()
		d.Backdate(t, "users", u.ID, asAt("2099-06-10T00:00:00Z"), nil)
		now := asAt("2099-06-16T09:00:00Z")
		for _, p := range []testdb.Prop{privProp, pubProp, d.CreatePersonalProp(t, u.ID, testdb.PropOpts{})} {
			d.Backdate(t, "forecasts", d.CreateForecast(t, u.ID, p.ID, 0.5).ID, now, &now)
		}
		d.SetNotificationPreference(t, u.ID, "admin.announcement", false)
		d.AddActiveDay(t, u.ID, "2099-06-17")
	}
	act(reader)
	before := asLoad(t, env, admin)

	fake := d.CreateUser(t, testdb.UserOpts{IsTest: true})
	d.AddMember(t, priv.ID, fake.ID, testdb.RoleForecaster)
	act(fake)
	d.CreateUser(t, testdb.UserOpts{IsTest: true, Deactivated: true})
	if after := asLoad(t, env, admin); !reflect.DeepEqual(after, before) {
		t.Errorf("after = %+v\nbefore  %+v", after, before)
	}

	// The same account unmarked counts everywhere, so the comparison above
	// is not passing because act did nothing.
	if _, err := env.Svc.SetUserIsTest(ctx, caller(admin), fake.ID, ops.UserTestUpdate{IsTest: false}); err != nil {
		t.Fatal(err)
	}
	counted := asLoad(t, env, admin)
	last := func(p []ops.PeriodCount) int64 { return p[len(p)-1].Count }
	for name, diff := range map[string]int64{
		"users.active":              counted.Users.Active - before.Users.Active,
		"users.new_this_month":      counted.Users.NewThisMonth - before.Users.NewThisMonth,
		"props.personal":            counted.Props.Personal - before.Props.Personal,
		"private members":           *asRow(counted, priv.ID).Members - *asRow(before, priv.ID).Members,
		"private forecasts":         asRow(counted, priv.ID).Forecasts - asRow(before, priv.ID).Forecasts,
		"public forecasters":        asRow(counted, pub.ID).Forecasters - asRow(before, pub.ID).Forecasters,
		"opt-outs":                  asOff(counted, "admin.announcement") - asOff(before, "admin.announcement"),
		"today":                     counted.ActiveUsers.Today - before.ActiveUsers.Today,
		"last_30_days_still_active": counted.ActiveUsers.Last30DaysStillActive - before.ActiveUsers.Last30DaysStillActive,
		"daily":                     last(counted.ActiveUsers.Daily) - last(before.ActiveUsers.Daily),
		"weekly":                    last(counted.ActiveUsers.Weekly) - last(before.ActiveUsers.Weekly),
		"monthly":                   last(counted.ActiveUsers.Monthly) - last(before.ActiveUsers.Monthly),
		"signups_by_month":          last(counted.SignupsByMonth) - last(before.SignupsByMonth),
		"forecasters_by_week":       last(counted.ForecastersByWeek) - last(before.ForecastersByWeek),
	} {
		if diff != 1 {
			t.Errorf("%s moved by %d once unmarked, want 1", name, diff)
		}
	}
	if diff := counted.Forecasts.Total - before.Forecasts.Total; diff != 3 {
		t.Errorf("forecasts.total moved by %d once unmarked, want 3", diff)
	}
}

func asSameRow(a, b ops.CompetitionStats) bool {
	eqInt := func(x, y *int64) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	eqFloat := func(x, y *float64) bool { return (x == nil) == (y == nil) && (x == nil || scClose(*x, *y)) }
	return a.ID == b.ID && a.Name == b.Name && a.State == b.State && eqInt(a.Members, b.Members) &&
		a.Forecasters == b.Forecasters && a.Props == b.Props && a.Forecasts == b.Forecasts && eqFloat(a.Complete, b.Complete)
}

// Every figure of E35 against one fixture, computed by hand. The database
// starts with the schema's seed: the System Admin (user 1, created 2000) and
// three public competitions (ids 1 to 3, created 2000, long ended).
func TestAdminStatsEveryFigure(t *testing.T) {
	env := asEnv(t)
	d := env.DB
	at := func(s string) *time.Time { v := asAt(s); return &v }

	// Users. admin and u1 joined this month; u2 and u4 last month (u4 is
	// deactivated); u3 one second before May; u5 in the first chart month.
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	u1, u2, u3 := d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})
	u4, u5 := d.CreateDeactivatedUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})
	for id, created := range map[int64]string{
		admin.ID: "2099-06-10T08:00:00Z", u1.ID: "2099-06-01T00:00:00Z", u2.ID: "2099-05-15T00:00:00Z",
		u3.ID: "2099-04-30T23:59:59Z", u4.ID: "2099-05-31T23:59:59.999Z", u5.ID: "2098-07-01T00:00:00Z",
	} {
		d.Backdate(t, "users", id, asAt(created), nil)
	}

	// Competitions, newest first: scoring and upcoming share a created_at
	// (the later id first), then open, priv, priv2, then the three seeds.
	priv := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, priv.ID, u1.ID, testdb.RoleForecaster)
	d.AddMember(t, priv.ID, u2.ID, testdb.RoleAdmin)
	priv2 := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, priv2.ID, u3.ID, testdb.RoleForecaster)
	pubOpen := asCompetition(t, d, "2099-06-01T00:00:00Z", "2099-07-01T00:00:00Z", "2099-12-31T00:00:00Z")
	pubUpcoming := asCompetition(t, d, "2099-07-01T00:00:00Z", "2099-08-01T00:00:00Z", "2099-09-01T00:00:00Z")
	pubScoring := asCompetition(t, d, "2099-01-01T00:00:00Z", "2099-06-01T00:00:00Z", "2099-07-01T00:00:00Z")
	d.Backdate(t, "competitions", priv.ID, asAt("2099-06-01T00:00:00Z"), nil)
	d.Backdate(t, "competitions", priv2.ID, asAt("2099-05-01T00:00:00Z"), nil)
	d.Backdate(t, "competitions", pubOpen.ID, asAt("2099-06-02T00:00:00Z"), nil)
	d.Backdate(t, "competitions", pubUpcoming.ID, asAt("2099-06-03T00:00:00Z"), nil)
	d.Backdate(t, "competitions", pubScoring.ID, asAt("2099-06-03T00:00:00Z"), nil)

	// Props: 2 + 1 + 1 + 3 in competitions; a personal one and an ownerless
	// standalone one (both "personal" on the page).
	pp1, pp2 := d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{}), d.CreateCompetitionProp(t, priv.ID, testdb.PropOpts{})
	pq := d.CreateCompetitionProp(t, priv2.ID, testdb.PropOpts{})
	po := d.CreateCompetitionProp(t, pubOpen.ID, testdb.PropOpts{})
	ps1, ps2 := d.CreateCompetitionProp(t, pubScoring.ID, testdb.PropOpts{}), d.CreateCompetitionProp(t, pubScoring.ID, testdb.PropOpts{})
	d.CreateCompetitionProp(t, pubScoring.ID, testdb.PropOpts{})
	personal := d.CreatePersonalProp(t, u1.ID, testdb.PropOpts{})
	d.CreateProp(t, testdb.PropOpts{})

	// Forecasts, with their creation and last change. last_7_days is
	// created_at >= 2099-06-10T12:00:00Z.
	forecast := func(u testdb.User, p testdb.Prop, created, updated string) {
		f := d.CreateForecast(t, u.ID, p.ID, 0.5)
		d.Backdate(t, "forecasts", f.ID, asAt(created), at(updated))
	}
	forecast(u1, pp1, "2099-06-16T09:00:00Z", "2099-06-16T09:00:00Z")      // week 06-15; last 7
	forecast(u1, pp2, "2099-06-10T12:00:00Z", "2099-06-10T12:00:00Z")      // week 06-08; last 7 (the boundary)
	forecast(u2, pp1, "2099-06-10T11:59:59Z", "2099-06-10T11:59:59Z")      // week 06-08; not last 7
	forecast(u3, po, "2099-04-01T00:00:00Z", "2099-06-15T00:00:00Z")       // weeks 03-30 and 06-15
	forecast(u1, ps1, "2098-01-01T00:00:00Z", "2098-01-01T00:00:00Z")      // no week
	forecast(u1, ps2, "2098-01-01T00:00:00Z", "2099-06-14T23:59:59Z")      // week 06-08
	forecast(u3, ps1, "2099-06-12T00:00:00Z", "2099-06-12T00:00:00Z")      // week 06-08; last 7
	forecast(u1, personal, "2099-06-17T11:00:00Z", "2099-06-17T11:00:00Z") // week 06-15; last 7
	// priv2: its one member and a site admin who is not one: complete 2/1.
	forecast(u3, pq, "2098-01-01T00:00:00Z", "2098-01-01T00:00:00Z")
	forecast(admin, pq, "2098-01-01T00:00:00Z", "2098-01-01T00:00:00Z")

	// Suggestions: two pending, one accepted, one rejected.
	d.CreateSuggestedProp(t, u1.ID, testdb.SuggestedPropOpts{})
	d.CreateSuggestedProp(t, u2.ID, testdb.SuggestedPropOpts{})
	d.CreateSuggestedProp(t, u3.ID, testdb.SuggestedPropOpts{Status: "accepted", DecidedBy: &admin.ID})
	d.CreateSuggestedProp(t, u3.ID, testdb.SuggestedPropOpts{Status: "rejected"})

	// Preferences. Off among active users: member_added u2; prop_added u3;
	// announcement u1, u2. u4's opt-out does not count (deactivated); u1's
	// explicit on is not an opt-out.
	d.SetNotificationPreference(t, u1.ID, "admin.announcement", false)
	d.SetNotificationPreference(t, u2.ID, "admin.announcement", false)
	d.SetNotificationPreference(t, u4.ID, "admin.announcement", false)
	d.SetNotificationPreference(t, u3.ID, "competition.prop_added", false)
	d.SetNotificationPreference(t, u1.ID, "competition.member_added", true)
	d.SetNotificationPreference(t, u2.ID, "competition.member_added", false)

	// Active days. Today is 2099-06-17; 7 days is day > 06-10, 30 days is
	// day > 05-18.
	d.AddActiveDay(t, u1.ID, "2099-06-17")
	d.AddActiveDay(t, u1.ID, "2099-06-15")
	d.AddActiveDay(t, u2.ID, "2099-06-17")
	d.AddActiveDay(t, u2.ID, "2099-04-30")
	d.AddActiveDay(t, u3.ID, "2099-06-11")
	d.AddActiveDay(t, admin.ID, "2099-06-10")
	d.AddActiveDay(t, u5.ID, "2099-05-19")
	d.AddActiveDay(t, 1, "2099-05-18")
	d.AddActiveDay(t, u4.ID, "2099-06-01")

	stats := asLoad(t, env, admin)

	if !stats.AsOf.Equal(asNow) || stats.AsOf.Location() != time.UTC {
		t.Errorf("as_of = %v", stats.AsOf)
	}
	if want := (ops.UserCounts{Active: 6, Deactivated: 1, NewThisMonth: 2, NewLastMonth: 2}); stats.Users != want {
		t.Errorf("users = %+v, want %+v", stats.Users, want)
	}
	if want := (ops.ForecastCounts{Total: 10, Last7Days: 4}); stats.Forecasts != want {
		t.Errorf("forecasts = %+v, want %+v", stats.Forecasts, want)
	}
	if want := (ops.PropCounts{InCompetitions: 7, Personal: 2}); stats.Props != want {
		t.Errorf("props = %+v, want %+v", stats.Props, want)
	}
	if want := (ops.SuggestionCounts{Pending: 2, Accepted: 1, Rejected: 1}); stats.Suggestions != want {
		t.Errorf("suggestions = %+v, want %+v", stats.Suggestions, want)
	}

	if stats.Competitions.Total != 8 || stats.Competitions.TakingForecasts != 3 {
		t.Errorf("competitions = total %d, taking forecasts %d", stats.Competitions.Total, stats.Competitions.TakingForecasts)
	}
	wantRows := []ops.CompetitionStats{
		{ID: pubScoring.ID, Name: pubScoring.Name, State: "scoring", Forecasters: 2, Props: 3, Forecasts: 3, Complete: f64(0.5)},
		{ID: pubUpcoming.ID, Name: pubUpcoming.Name, State: "upcoming"},
		{ID: pubOpen.ID, Name: pubOpen.Name, State: "open", Forecasters: 1, Props: 1, Forecasts: 1, Complete: f64(1)},
		{ID: priv.ID, Name: priv.Name, State: "open", Members: i64(2), Forecasters: 2, Props: 2, Forecasts: 3, Complete: f64(0.75)},
		// Not capped at 1: a site admin forecast without being a member.
		{ID: priv2.ID, Name: priv2.Name, State: "open", Members: i64(1), Forecasters: 2, Props: 1, Forecasts: 2, Complete: f64(2)},
		{ID: 3, Name: "2026 Public Competition", State: "final"},
		{ID: 2, Name: "2025 Public Competition", State: "final"},
		{ID: 1, Name: "2024 Public Competition", State: "final"},
	}
	if len(stats.Competitions.Rows) != len(wantRows) {
		t.Fatalf("rows = %+v", stats.Competitions.Rows)
	}
	for i, want := range wantRows {
		if got := stats.Competitions.Rows[i]; !asSameRow(got, want) {
			t.Errorf("row %d = %+v\n   want %+v", i, got, want)
		}
	}

	wantNotifications := []ops.NotificationOptOut{
		{Type: "competition.member_added", Label: "Added to a competition", Description: "When someone adds you to a private competition.", Off: 1},
		{Type: "competition.prop_added", Label: "New props", Description: "When a prop is added to an open competition of yours.", Off: 1},
		{Type: "admin.announcement", Label: "Announcements", Description: "Occasional messages to everyone on Haruspex, like the yearly call for prop ideas.", Off: 2},
	}
	if len(stats.Notifications) != 3 {
		t.Fatalf("notifications = %+v", stats.Notifications)
	}
	for i, want := range wantNotifications {
		if stats.Notifications[i] != want {
			t.Errorf("notification %d = %+v\n            want %+v", i, stats.Notifications[i], want)
		}
	}

	au := stats.ActiveUsers
	if au.Today != 2 || au.Last7Days != 3 || au.Last30Days != 6 || au.Last30DaysStillActive != 5 {
		t.Errorf("active = %d %d %d %d, want 2 3 6 5", au.Today, au.Last7Days, au.Last30Days, au.Last30DaysStillActive)
	}

	// Each series, whole: counts by index, every start the period's first
	// instant, consecutive and oldest first.
	series := func(name string, got []ops.PeriodCount, first time.Time, next func(time.Time) time.Time, counts map[int]int64, n int) {
		t.Helper()
		if len(got) != n {
			t.Fatalf("%s has %d entries, want %d", name, len(got), n)
		}
		start := first
		for i, p := range got {
			if !p.Start.Equal(start) || p.Count != counts[i] {
				t.Errorf("%s[%d] = %s %d, want %s %d", name, i, p.Start.Format(time.RFC3339), p.Count, start.Format(time.RFC3339), counts[i])
			}
			start = next(start)
		}
	}
	addDays := func(n int) func(time.Time) time.Time {
		return func(t time.Time) time.Time { return t.AddDate(0, 0, n) }
	}
	addMonth := func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }

	series("signups_by_month", stats.SignupsByMonth, asAt("2098-07-01T00:00:00Z"), addMonth,
		map[int]int64{0: 1, 9: 1, 10: 2, 11: 2}, 12)
	series("forecasters_by_week", stats.ForecastersByWeek, asAt("2099-03-30T00:00:00Z"), addDays(7),
		map[int]int64{0: 1, 10: 3, 11: 2}, 12)
	series("active daily", au.Daily, asAt("2099-05-19T00:00:00Z"), addDays(1),
		map[int]int64{0: 1, 13: 1, 22: 1, 23: 1, 27: 1, 29: 2}, 30)
	series("active weekly", au.Weekly, asAt("2099-06-15T00:00:00Z").AddDate(0, 0, -7*25), addDays(7),
		map[int]int64{18: 1, 21: 2, 23: 1, 24: 2, 25: 2}, 26)
	series("active monthly", au.Monthly, asAt("2098-07-01T00:00:00Z"), addMonth,
		map[int]int64{9: 1, 10: 2, 11: 5}, 12)
}

func TestGetAdminStatsRefusals(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})

	_, err := svc.GetAdminStats(ctx, opstest.Anonymous)
	opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in to see stats")
	_, err = svc.GetAdminStats(ctx, caller(reader))
	opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can see stats")
	_, err = svc.GetAdminStats(ctx, &ops.Caller{User: caller(reader).User, Impersonator: &caller(admin).User})
	opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can see stats")
	_, err = svc.GetAdminStats(cancelled(), caller(admin))
	opstest.WantError(t, err, ops.CodeDatabase, "Failed to load stats")

	// A site admin's bearer token gets none of it: the figures cover every
	// private competition, which a token never sees.
	_, err = svc.GetAdminStats(ctx, opstest.BearerCaller(admin, ops.ScopeRead))
	opstest.WantError(t, err, ops.CodeUnauthorized, "Stats are not available to API tokens")
}
