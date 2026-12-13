package ops_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Other people's forecasts, and the averages made of them, are held back
// until the prop's forecasting closes or the prop is settled (DECISIONS.md,
// 87). The rule lives in the policies on forecasts and forecast_options, so
// everything here reads through DB.App as app_user.

// frWorld is one database with a cast that has all forecast every prop:
// alice, bob, the member and the private competition's admin, in that order,
// with frValues.
type frWorld struct {
	*opstest.Env
	private                                     testdb.Competition
	alice, bob, member, admin, outsider, siteAd testdb.User
}

var frValues = []float64{0.2, 0.6, 0.9, 0.5}

const frAverage = 0.55

func frNewWorld(t *testing.T) *frWorld {
	t.Helper()
	env := opstest.New(t)
	d := env.DB
	w := &frWorld{Env: env, private: d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})}
	for _, u := range []*testdb.User{&w.alice, &w.bob, &w.member, &w.admin, &w.outsider} {
		*u = d.CreateUser(t, testdb.UserOpts{})
	}
	w.siteAd = d.CreateAdminUser(t, testdb.UserOpts{})
	for _, u := range []testdb.User{w.alice, w.bob, w.member} {
		d.AddMember(t, w.private.ID, u.ID, testdb.RoleForecaster)
	}
	d.AddMember(t, w.private.ID, w.admin.ID, testdb.RoleAdmin)
	return w
}

func (w *frWorld) cast() []testdb.User {
	return []testdb.User{w.alice, w.bob, w.member, w.admin}
}

// prop makes a prop of the kind with a forecast by each of the cast. A choice
// forecast gives p to the first option and 1-p to the second.
func (w *frWorld) prop(t *testing.T, kind string, competitionID *int64, due *time.Time) testdb.Prop {
	t.Helper()
	opts := testdb.PropOpts{CompetitionID: competitionID, ForecastsDueDate: due}
	if kind == testdb.KindBinary {
		p := w.DB.CreateProp(t, opts)
		for i, u := range w.cast() {
			w.DB.CreateForecast(t, u.ID, p.ID, frValues[i])
		}
		return p
	}
	p, options := w.DB.CreateChoiceProp(t, kind, []string{"A", "B"}, opts)
	for i, u := range w.cast() {
		w.DB.CreateChoiceForecast(t, u.ID, p.ID, fcSeedProbs(options, frValues[i], 1-frValues[i]))
	}
	return p
}

type frCaller struct {
	name   string
	caller *ops.Caller
	// own is the caller's forecast, nil for someone who made none.
	own *float64
	// private says whether the private competition is visible at all.
	private bool
	// always says the caller sees everything, released or not.
	always bool
}

func (w *frWorld) callers() []frCaller {
	impersonated := caller(w.member)
	impersonated.Impersonator = &ops.User{ID: w.siteAd.ID, Name: w.siteAd.Name, IsAdmin: true}
	scopes := []string{"haruspex:read", "haruspex:write"}
	mine, admins := &frValues[2], &frValues[3]
	return []frCaller{
		{name: "anonymous"},
		{name: "outsider", caller: caller(w.outsider)},
		{name: "fellow member", caller: caller(w.member), own: mine, private: true},
		{name: "private competition admin", caller: caller(w.admin), own: admins, private: true},
		{name: "site admin", caller: caller(w.siteAd), private: true, always: true},
		{name: "site admin impersonating the member", caller: impersonated, own: mine, private: true},
		{name: "member's bearer token", caller: opstest.BearerCaller(w.member, scopes...), own: mine, private: true},
		// The member view hides the private competition from it, as ever.
		{name: "site admin's bearer token", caller: opstest.BearerCaller(w.siteAd, scopes...), always: true},
	}
}

// look describes everything the caller can learn about a prop's forecasts:
// whose they can read (E20), the averages (E25 and E15) and how many raw
// option rows the policies show.
func (w *frWorld) look(t *testing.T, c frCaller, p testdb.Prop) string {
	t.Helper()
	list, err := w.Svc.ListForecasts(ctx, c.caller, ops.ForecastFilter{PropID: &p.ID})
	wantOK(t, err)
	who := []string{}
	for _, f := range list {
		i := slices.IndexFunc(w.cast(), func(u testdb.User) bool { return u.ID == f.UserID })
		who = append(who, []string{"alice", "bob", "member", "admin"}[i])
	}
	slices.Sort(who)

	userID := w.outsider.ID
	actor := db.Nobody
	if id, ok := c.caller.UserID(); ok {
		userID, actor = id, db.User(id)
	}
	row := "no row"
	props, err := w.Svc.ListPropsWithUserForecasts(ctx, c.caller, userID, ops.ID(*p.CompetitionID))
	wantOK(t, err)
	for _, r := range props {
		if r.PropID == p.ID {
			row = fmt.Sprintf("you %s, average %s", frNum(r.UserForecast), frNum(r.CommunityAverage))
			row += frOptions(r.Options)
		}
	}
	one := "no prop"
	if prop, err := w.Svc.GetProp(ctx, c.caller, p.ID); err != nil {
		t.Fatal(err)
	} else if prop != nil {
		one = "prop" + frOptions(prop.Options)
	}

	rawOptions := 0
	wantOK(t, w.DB.App.WithRLS(ctx, actor, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM forecast_options WHERE prop_id = $1`, p.ID).Scan(&rawOptions)
	}))
	return fmt.Sprintf("%v; %s; %s; %d option rows", who, row, one, rawOptions)
}

func frNum(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func frOptions(options []ops.PropOptionSummary) string {
	out := ""
	for _, o := range options {
		out += fmt.Sprintf(" [you %s, average %s]", frNum(o.UserForecast), frNum(o.CommunityAverage))
	}
	return out
}

// want is what look must say.
func (c frCaller) want(kind string, private, released bool) string {
	if private && !c.private {
		// A bearer site admin is kept out by the member view; the raw rows
		// are the database's, which shows a site admin everything.
		raw := 0
		if c.always && kind != testdb.KindBinary {
			raw = 8
		}
		return fmt.Sprintf("[]; no row; no prop; %d option rows", raw)
	}
	who, rows := "[]", 0
	if c.own != nil {
		who, rows = "[member]", 2
		if *c.own == frValues[3] {
			who = "[admin]"
		}
	}
	avg, rest := (*float64)(nil), (*float64)(nil)
	if released || c.always {
		who, rows = "[admin alice bob member]", 8
		avg, rest = testdb.Ptr(frAverage), testdb.Ptr(1-frAverage)
	}
	if kind == testdb.KindBinary {
		return fmt.Sprintf("%s; you %s, average %s; prop; 0 option rows", who, frNum(c.own), frNum(avg))
	}
	var other *float64
	if c.own != nil {
		other = testdb.Ptr(1 - *c.own)
	}
	options := frOptions([]ops.PropOptionSummary{
		{UserForecast: c.own, CommunityAverage: avg}, {UserForecast: other, CommunityAverage: rest},
	})
	return fmt.Sprintf("%s; you -, average -%s; prop%s; %d option rows", who, options, options, rows)
}

func TestForecastsAreHeldBackUntilForecastingCloses(t *testing.T) {
	w := frNewWorld(t)
	d := w.DB
	open := fcOpenCompetition(t, d)
	closed := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
	upcoming := d.CreateCompetition(t, testdb.CompetitionOpts{
		ForecastsOpenDate: time.Now().Add(7 * day), ForecastsCloseDate: time.Now().Add(14 * day), EndDate: time.Now().Add(60 * day),
	})
	past, future := testdb.Ptr(time.Now().Add(-time.Hour)), testdb.Ptr(time.Now().Add(time.Hour))

	// Settling goes through the operations, as it does on the site.
	settle := func(t *testing.T, p testdb.Prop) {
		in := ops.ResolveRequest{Resolution: testdb.Ptr(true)}
		if p.Kind != testdb.KindBinary {
			ids := w.optionIDs(t, p.ID)
			in = ops.ResolveRequest{Outcomes: []ops.OptionOutcome{{OptionID: ids[0], Outcome: true}, {OptionID: ids[1]}}}
		}
		wantOK(t, w.Svc.ResolveProp(ctx, caller(w.siteAd), p.ID, in))
	}
	void := func(t *testing.T, p testdb.Prop) {
		wantOK(t, w.Svc.ResolveProp(ctx, caller(w.siteAd), p.ID, ops.ResolveRequest{Voided: ops.Void}))
	}
	unsettle := func(t *testing.T, p testdb.Prop) {
		wantOK(t, w.Svc.UnresolveProp(ctx, caller(w.siteAd), p.ID))
	}

	scenarios := []struct {
		name        string
		competition testdb.Competition
		due         *time.Time
		then        []func(*testing.T, testdb.Prop)
		released    bool
	}{
		{name: "open", competition: open},
		{name: "not yet open for forecasting", competition: upcoming},
		{name: "past the competition's deadline", competition: closed, released: true},
		{name: "past its own deadline, before the competition's", competition: open, due: past, released: true},
		{name: "before its own deadline, past the competition's", competition: closed, due: future},
		{name: "settled early", competition: open, then: []func(*testing.T, testdb.Prop){settle}, released: true},
		{name: "voided early", competition: open, then: []func(*testing.T, testdb.Prop){void}, released: true},
		{name: "settled early, then un-resolved", competition: open, then: []func(*testing.T, testdb.Prop){settle, unsettle}},
		{name: "voided early, then un-resolved", competition: open, then: []func(*testing.T, testdb.Prop){void, unsettle}},
		{name: "private, no deadline", competition: w.private},
		{name: "private, open", competition: w.private, due: future},
		{name: "private, closed", competition: w.private, due: past, released: true},
		{name: "private, no deadline, settled", competition: w.private, then: []func(*testing.T, testdb.Prop){settle}, released: true},
		{name: "private, open, voided", competition: w.private, due: future, then: []func(*testing.T, testdb.Prop){void}, released: true},
		{name: "private, settled, then un-resolved", competition: w.private, then: []func(*testing.T, testdb.Prop){settle, unsettle}},
	}
	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			for _, kind := range []string{testdb.KindBinary, testdb.KindOneOf, testdb.KindAnyOf} {
				t.Run(kind, func(t *testing.T) {
					p := w.prop(t, kind, &s.competition.ID, s.due)
					for _, step := range s.then {
						step(t, p)
					}
					for _, c := range w.callers() {
						if got, want := w.look(t, c, p), c.want(kind, s.competition.IsPrivate, s.released); got != want {
							t.Errorf("%s:\n got  %s\n want %s", c.name, got, want)
						}
					}
				})
			}
		})
	}
}

func (w *frWorld) optionIDs(t *testing.T, propID int64) []int64 {
	t.Helper()
	rows, err := w.DB.Owner.Query(ctx, `SELECT id FROM prop_options WHERE prop_id = $1 ORDER BY position`, propID)
	wantOK(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	wantOK(t, err)
	return ids
}

// A personal prop is its owner's alone, released or not; the average of one
// forecast is held back like any other.
func TestPersonalPropsStayTheirOwnersAlone(t *testing.T) {
	w := frNewWorld(t)
	d := w.DB
	for _, tc := range []struct {
		name    string
		due     *time.Time
		average *float64
	}{
		{"no deadline", nil, nil},
		{"open", testdb.Ptr(time.Now().Add(time.Hour)), nil},
		{"closed", testdb.Ptr(time.Now().Add(-time.Hour)), testdb.Ptr(0.3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := d.CreatePersonalProp(t, w.member.ID, testdb.PropOpts{ForecastsDueDate: tc.due})
			d.CreateForecast(t, w.member.ID, p.ID, 0.3)
			rows, err := w.Svc.ListPropsWithUserForecasts(ctx, caller(w.member), w.member.ID, ops.NullID)
			wantOK(t, err)
			i := slices.IndexFunc(rows, func(r ops.PropWithUserForecast) bool { return r.PropID == p.ID })
			if i < 0 || frNum(rows[i].UserForecast) != "0.30" || frNum(rows[i].CommunityAverage) != frNum(tc.average) {
				t.Errorf("row = %+v, want your forecast 0.30 and average %s", rows, frNum(tc.average))
			}
			list, err := w.Svc.ListForecasts(ctx, caller(w.alice), ops.ForecastFilter{PropID: &p.ID})
			wantOK(t, err)
			if len(list) != 0 {
				t.Errorf("another user reads %d forecasts on it", len(list))
			}
		})
	}
}

// The database's definition of "released" is the one the site uses for "no
// longer open", and the one benchmarks already had.
func TestReleasedPropsAreTheOnesNoLongerOpen(t *testing.T) {
	w := frNewWorld(t)
	d := w.DB
	open := fcOpenCompetition(t, d)
	closed := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
	upcoming := d.CreateCompetition(t, testdb.CompetitionOpts{
		ForecastsOpenDate: time.Now().Add(7 * day), ForecastsCloseDate: time.Now().Add(14 * day), EndDate: time.Now().Add(60 * day),
	})
	past, future := testdb.Ptr(time.Now().Add(-time.Hour)), testdb.Ptr(time.Now().Add(time.Hour))
	for _, due := range []*time.Time{nil, past, future} {
		for _, settled := range []string{"", "answer", "void"} {
			props := []testdb.Prop{
				d.CreateProp(t, testdb.PropOpts{ForecastsDueDate: due}),
				d.CreatePersonalProp(t, w.siteAd.ID, testdb.PropOpts{ForecastsDueDate: due}),
			}
			for _, c := range []testdb.Competition{open, closed, upcoming, w.private} {
				props = append(props, d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{ForecastsDueDate: due}))
			}
			for _, p := range props {
				switch settled {
				case "answer":
					d.CreateResolution(t, p.ID, false, testdb.ResolutionOpts{})
				case "void":
					d.CreateVoidResolution(t, p.ID, testdb.ResolutionOpts{})
				}
			}
		}
	}
	all, err := w.Svc.ListProps(ctx, caller(w.siteAd), nil, nil)
	wantOK(t, err)
	if len(all) != 54 {
		t.Fatalf("%d props, want 54", len(all))
	}
	for _, p := range all {
		var released, benchmark bool
		wantOK(t, w.DB.App.WithRLS(ctx, db.User(w.siteAd.ID), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT $1::int IN (SELECT released_prop_ids()), benchmark_released($1::int)`, p.PropID).
				Scan(&released, &benchmark)
		}))
		status := rules.GetPropStatusFromProp(rules.PropDeadlines{
			PropForecastsDueDate: p.PropForecastsDueDate, CompetitionForecastsCloseDate: p.CompetitionForecastsCloseDate,
			CompetitionIsPrivate: p.CompetitionIsPrivate, Resolution: p.Resolution, ResolutionID: p.ResolutionID, ResolutionVoided: p.ResolutionVoided,
		}, time.Now())
		if want := status != rules.PropStatusOpen; released != want || benchmark != want {
			t.Errorf("prop %+v is %s: released = %v, benchmark_released = %v, want %v", p, status, released, benchmark, want)
		}
	}
}

// Who has forecast, and how many, is not secret: the leaderboard's
// completeness and the list of props someone still owes come out the same as
// if every forecast were readable.
func TestHeldBackForecastsStillCount(t *testing.T) {
	w := frNewWorld(t)
	d := w.DB
	public := fcOpenCompetition(t, d)
	for _, c := range []testdb.Competition{public, w.private} {
		name := map[bool]string{false: "public", true: "private"}[c.IsPrivate]
		t.Run(name, func(t *testing.T) {
			settled := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
			stillOpen := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
			voided := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
			// Alice and the member have forecast everything that counts;
			// Bob and the admin owe the open one.
			for _, u := range w.cast() {
				d.CreateForecast(t, u.ID, settled.ID, 0.5)
			}
			d.CreateForecast(t, w.alice.ID, stillOpen.ID, 0.5)
			d.CreateForecast(t, w.member.ID, stillOpen.ID, 0.5)
			d.CreateForecast(t, w.bob.ID, voided.ID, 0.5)
			d.CreateResolution(t, settled.ID, true, testdb.ResolutionOpts{})
			d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})

			for _, caller := range w.callers() {
				visible := !c.IsPrivate || caller.private
				if caller.caller != nil {
					scores, err := w.Svc.GetCompetitionScores(ctx, caller.caller, c.ID, false)
					wantOK(t, err)
					want := []int64{}
					if visible {
						want = []int64{w.bob.ID, w.admin.ID}
					}
					slices.Sort(scores.IncompleteUserIDs)
					if !slices.Equal(scores.IncompleteUserIDs, want) {
						t.Errorf("%s: incomplete = %v, want %v", caller.name, scores.IncompleteUserIDs, want)
					}
				}
				for _, owed := range []struct {
					user testdb.User
					want []int64
				}{
					{w.alice, nil}, {w.bob, []int64{stillOpen.ID}}, {w.outsider, []int64{settled.ID, stillOpen.ID}},
				} {
					list, err := w.Svc.ListUnforecastedProps(ctx, caller.caller, c.ID, owed.user.ID)
					wantOK(t, err)
					want := owed.want
					if !visible {
						want = nil
					}
					if !fcSameIDs(fcPropIDs(list), want...) {
						t.Errorf("%s: user %d owes %v, want %v", caller.name, owed.user.ID, fcPropIDs(list), want)
					}
				}
			}
		})
	}

	// The functions behind both answer app_user for itself: a private
	// competition the actor is not in gives nothing, whatever the query.
	t.Run("the counting functions honour the competition's privacy", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			actor db.Actor
			want  int
		}{
			{"anonymous", db.Nobody, 0}, {"outsider", db.User(w.outsider.ID), 0},
			{"member", db.User(w.member.ID), 4}, {"site admin", db.User(w.siteAd.ID), 4},
		} {
			var counts, props int
			wantOK(t, d.App.WithRLS(ctx, tc.actor, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM unvoided_forecast_counts($1::int)),
					(SELECT count(*) FROM forecasted_prop_ids($1::int, $2::int))`, w.private.ID, w.alice.ID).Scan(&counts, &props)
			}))
			wantProps := 0
			if tc.want > 0 {
				wantProps = 2
			}
			if counts != tc.want || props != wantProps {
				t.Errorf("%s: %d counted, %d props, want %d and %d", tc.name, counts, props, tc.want, wantProps)
			}
		}
	})
}

// Nothing about a hidden forecast answers differently from a forecast that
// does not exist.
func TestAHiddenForecastCannotBeInferred(t *testing.T) {
	w := frNewWorld(t)
	d := w.DB
	c := fcOpenCompetition(t, d)
	p := d.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
	theirs := d.CreateForecast(t, w.alice.ID, p.ID, 0.2)
	me := caller(w.member)

	t.Run("changing it is refused as a missing one is", func(t *testing.T) {
		for _, value := range []ops.ForecastUpdate{fcValue(0.9), fcValue(1.5), {Forecast: ops.Null[float64]()}} {
			for _, id := range []int64{theirs.ID, missingID} {
				opstest.WantError(t, w.Svc.UpdateForecast(ctx, me, id, value, fcOnlyForecast), ops.CodeValidation, fcNotFound)
			}
		}
		if h := fcStoredHeader(t, d, theirs.ID); *h.Forecast != 0.2 {
			t.Errorf("stored forecast = %v", *h.Forecast)
		}
	})

	t.Run("no filter or sort of E20 reaches it", func(t *testing.T) {
		mine := d.CreateForecast(t, w.member.ID, p.ID, 0.7)
		for _, key := range []string{"", "forecast", "score", "forecast_created_at", "forecast_updated_at", "forecast_id", "user_name"} {
			sort, ok := ops.ParseForecastSort(key, "desc")
			if !ok {
				t.Fatalf("sort %q refused", key)
			}
			for _, f := range []ops.ForecastFilter{
				{PropID: &p.ID}, {Competition: testdb.Ptr(ops.ID(c.ID))}, {Competition: testdb.Ptr(ops.ID(c.ID)), Resolution: []*bool{nil}},
			} {
				f.Sort = sort
				list, err := w.Svc.ListForecasts(ctx, me, f)
				wantOK(t, err)
				if !fcSameIDs(fcForecastIDs(list), mine.ID) {
					t.Errorf("sort %q, filter %+v: %v", key, f, fcForecastIDs(list))
				}
			}
			list, err := w.Svc.ListForecasts(ctx, me, ops.ForecastFilter{UserID: &w.alice.ID, Sort: sort})
			wantOK(t, err)
			if len(list) != 0 {
				t.Errorf("sort %q: alice's forecasts are listed", key)
			}
		}
	})

	t.Run("asking for someone else's column gives an empty one", func(t *testing.T) {
		rows, err := w.Svc.ListPropsWithUserForecasts(ctx, me, w.alice.ID, ops.ID(c.ID))
		wantOK(t, err)
		if len(rows) != 1 || rows[0].UserForecast != nil || rows[0].UserForecastID != nil || rows[0].CommunityAverage != nil {
			t.Errorf("rows = %+v", rows)
		}
	})
}

// What a reader may do with their own forecast is unchanged by its being
// hidden from everyone else: the insert and the upsert return the new row's
// id, which needs the reading policy to pass for it.
func TestOwnForecastsAreStillWrittenWhileHeldBack(t *testing.T) {
	w := frNewWorld(t)
	for _, c := range []testdb.Competition{fcOpenCompetition(t, w.DB), w.private} {
		me := caller(w.member)
		p := w.DB.CreateCompetitionProp(t, c.ID, testdb.PropOpts{})
		id, err := w.Svc.CreateForecast(ctx, me, ops.ForecastCreate{PropID: p.ID, Forecast: 0.4})
		wantOK(t, err)
		wantOK(t, w.Svc.UpdateForecast(ctx, me, id, fcValue(0.8), fcOnlyForecast))
		if h := fcStoredHeader(t, w.DB, id); *h.Forecast != 0.8 {
			t.Errorf("stored = %v, want 0.8", *h.Forecast)
		}
		choice, options := w.DB.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &c.ID})
		first, err := w.Svc.SaveChoiceForecast(ctx, me, choice.ID, fcSave(options, 0.1, 0.9))
		wantOK(t, err)
		again, err := w.Svc.SaveChoiceForecast(ctx, me, choice.ID, fcSave(options, 0.3, 0.7))
		wantOK(t, err)
		if first != again || !fcSameOptions(fcStoredOptions(t, w.DB, again), options, 0.3, 0.7) {
			t.Errorf("saved %d then %d: %v", first, again, fcStoredOptions(t, w.DB, again))
		}
	}
}
