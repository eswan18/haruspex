package ops_test

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Forecasts (E20 to E26). Ports lib/db_actions/forecasts.test.ts,
// forecasts.unit.test.ts (the cases that say something about behaviour; the
// ones that only exercised a mocked query builder are listed where they would
// have gone), and the forecast cases of tests/integration/user-actions-rls,
// choice-props-rls and voided-props-schema.

const (
	fcSignedOut     = "You've been signed out. Sign in again to send this."
	fcPastCreate    = "Cannot create forecasts past the due date"
	fcPastUpdate    = "Cannot update forecasts past the due date"
	fcPastSave      = "Cannot save forecasts past the due date"
	fcUsePerOption  = "Use the per-option form for this proposition"
	fcCreateFailed  = "Failed to create forecast"
	fcUpdateFailed  = "Failed to update forecast"
	fcPropNotFound  = "Proposition not found"
	fcNotFound      = "Forecast not found"
	fcYesNoInstead  = "This is a yes/no proposition; submit a single probability instead"
	fcMustSumTo100  = "Probabilities for a pick-one prop must sum to 100%"
	fcBetween0And1  = "Probabilities must be between 0 and 1"
	fcLoggedInToSay = "You must be logged in to forecast"
	fcOutOfRange    = "Forecast must be between 0 and 1"
	fcSettled       = "This prop has been resolved; forecasts are closed"
)

// fcOpenCompetition is a public competition whose forecasts close in a week.
// (The factory's default closes "now", which would refuse every forecast.)
func fcOpenCompetition(t *testing.T, d *testdb.DB) testdb.Competition {
	t.Helper()
	return d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(7 * day)})
}

// fcClosedCompetition is a public competition whose forecasts closed
// yesterday, so everyone's forecasts in it are readable.
func fcClosedCompetition(t *testing.T, d *testdb.DB) testdb.Competition {
	t.Helper()
	return d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
}

// fcSetDue moves a prop's own deadline: a past one closes it, which also
// makes everyone's forecasts on it readable.
func fcSetDue(t *testing.T, d *testdb.DB, propID int64, due time.Time) {
	t.Helper()
	if _, err := d.Owner.Exec(ctx, `UPDATE props SET forecasts_due_date = $2 WHERE id = $1`, propID, due); err != nil {
		t.Fatal(err)
	}
}

// fcProbs pairs options with probabilities, in order.
func fcProbs(options []testdb.PropOption, ps ...float64) []ops.OptionProbability {
	out := make([]ops.OptionProbability, len(ps))
	for i, p := range ps {
		out[i] = ops.OptionProbability{OptionID: options[i].ID, Probability: p}
	}
	return out
}

func fcSeedProbs(options []testdb.PropOption, ps ...float64) []testdb.OptionProbability {
	out := make([]testdb.OptionProbability, len(ps))
	for i, p := range ps {
		out[i] = testdb.OptionProbability{OptionID: options[i].ID, Probability: p}
	}
	return out
}

func fcOutcomes(options []testdb.PropOption, outcomes ...bool) []testdb.OptionOutcome {
	out := make([]testdb.OptionOutcome, len(outcomes))
	for i, o := range outcomes {
		out[i] = testdb.OptionOutcome{OptionID: options[i].ID, Outcome: o}
	}
	return out
}

func fcSave(options []testdb.PropOption, ps ...float64) ops.ChoiceForecastSave {
	return ops.ChoiceForecastSave{Probabilities: fcProbs(options, ps...)}
}

func fcValue(v float64) ops.ForecastUpdate { return ops.ForecastUpdate{Forecast: ops.Some(v)} }

var fcOnlyForecast = []string{"forecast"}

// fcCancelled is a context that is already cancelled: the one way to make a
// transaction fail that no rule anticipates.
func fcCancelled() (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(ctx)
	cancel()
	return c, cancel
}

// fcStoredOptions reads a forecast's option rows through the owner, by
// option id.
func fcStoredOptions(t *testing.T, d *testdb.DB, forecastID int64) []testdb.OptionProbability {
	t.Helper()
	rows, err := d.Owner.Query(ctx, `SELECT option_id, probability FROM forecast_options WHERE forecast_id = $1 ORDER BY option_id`, forecastID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[testdb.OptionProbability])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fcSameOptions(got []testdb.OptionProbability, options []testdb.PropOption, ps ...float64) bool {
	if len(got) != len(ps) {
		return false
	}
	for i, p := range ps {
		if got[i].OptionID != options[i].ID || got[i].Probability != p {
			return false
		}
	}
	return true
}

type fcHeader struct {
	UserID    int64
	PropID    int64
	Forecast  *float64
	UpdatedAt time.Time
}

// fcStoredHeader reads a forecasts row through the owner; nil when gone.
func fcStoredHeader(t *testing.T, d *testdb.DB, forecastID int64) *fcHeader {
	t.Helper()
	var h fcHeader
	err := d.Owner.QueryRow(ctx, `SELECT user_id, prop_id, forecast::float8, updated_at FROM forecasts WHERE id = $1`, forecastID).
		Scan(&h.UserID, &h.PropID, &h.Forecast, &h.UpdatedAt)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return &h
}

func fcCountForecasts(t *testing.T, d *testdb.DB, propID int64) int {
	t.Helper()
	var n int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, propID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func fcPropIDs(props []ops.VProp) []int64 {
	ids := make([]int64, len(props))
	for i, p := range props {
		ids[i] = p.PropID
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func fcForecastIDs(list []ops.VForecast) []int64 {
	ids := make([]int64, len(list))
	for i, f := range list {
		ids[i] = f.ForecastID
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func fcSameIDs(got []int64, want ...int64) bool {
	want = append([]int64(nil), want...)
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func fcClose(a, b float64) bool { return math.Abs(a-b) < 1e-10 }

// fcSetResolutionUpdatedAt pins when a prop was resolved, for ordering.
func fcSetResolutionUpdatedAt(t *testing.T, d *testdb.DB, propID int64, when time.Time) {
	t.Helper()
	// The updated_at trigger would overwrite the value; switch it off for
	// this one statement's session.
	tx, err := d.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE resolutions SET updated_at = $2 WHERE prop_id = $1`, propID, when); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestGetRecentlyResolvedForecasts(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("should return only resolved forecasts for the specified user", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		resolved := d.CreateProp(t, testdb.PropOpts{})
		unresolved := d.CreateProp(t, testdb.PropOpts{})
		othersProp := d.CreateProp(t, testdb.PropOpts{})
		mine := d.CreateForecast(t, user.ID, resolved.ID, 0.8)
		d.CreateForecast(t, user.ID, unresolved.ID, 0.4)
		d.CreateForecast(t, other.ID, othersProp.ID, 0.5)
		d.CreateForecast(t, other.ID, resolved.ID, 0.1)
		d.CreateResolution(t, resolved.ID, true, testdb.ResolutionOpts{})
		d.CreateResolution(t, othersProp.ID, false, testdb.ResolutionOpts{})

		got, err := svc.ListRecentlyResolvedForecasts(ctx, caller(user), user.ID, ops.DefaultRecentlyResolvedLimit)
		wantOK(t, err)
		if len(got) != 1 || got[0].ForecastID != mine.ID || got[0].UserID != user.ID || got[0].PropID != resolved.ID {
			t.Fatalf("got %+v", got)
		}
		f := got[0]
		if f.Forecast == nil || *f.Forecast != 0.8 || f.Score == nil || !fcClose(*f.Score, 0.04) {
			t.Errorf("forecast %v score %v, want 0.8 and 0.04", f.Forecast, f.Score)
		}
		if f.Resolution == nil || !*f.Resolution || f.ResolutionID == nil || f.ResolutionVoided == nil || *f.ResolutionVoided {
			t.Errorf("resolution columns = %+v", f)
		}
		if f.Options == nil || len(f.Options) != 0 {
			t.Errorf("options = %#v, want an empty list for a binary prop", f.Options)
		}
		if f.ForecastCreatedAt.Location() != time.UTC || f.ResolutionUpdatedAt == nil || f.ResolutionUpdatedAt.Location() != time.UTC {
			t.Errorf("timestamps are not UTC: %v %v", f.ForecastCreatedAt, f.ResolutionUpdatedAt)
		}

		// Any user's, for any caller who can see the prop: anonymous too.
		anon, err := svc.ListRecentlyResolvedForecasts(ctx, opstest.Anonymous, user.ID, 3)
		wantOK(t, err)
		if len(anon) != 1 || anon[0].ForecastID != mine.ID {
			t.Errorf("anonymous got %+v", anon)
		}
	})

	t.Run("should return resolved choice props with their options, newest first", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		binary := d.CreateProp(t, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, binary.ID, 0.7)
		d.CreateResolution(t, binary.ID, true, testdb.ResolutionOpts{})
		choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"North", "South", "East", "West"}, testdb.PropOpts{})
		d.CreateChoiceForecast(t, user.ID, choice.ID, fcSeedProbs(options, 0.4, 0.3, 0.2, 0.1))
		d.CreateChoiceForecast(t, other.ID, choice.ID, fcSeedProbs(options, 0.2, 0.3, 0.2, 0.3))
		d.CreateChoiceResolution(t, choice.ID, fcOutcomes(options, false, true, false, false), testdb.ResolutionOpts{})
		fcSetResolutionUpdatedAt(t, d, binary.ID, time.Now().Add(-time.Hour))
		fcSetResolutionUpdatedAt(t, d, choice.ID, time.Now())

		// Asked by someone else: the options carry the REQUESTED user's
		// probabilities, not the caller's.
		got, err := svc.ListRecentlyResolvedForecasts(ctx, caller(other), user.ID, 3)
		wantOK(t, err)
		if len(got) != 2 || got[0].PropID != choice.ID || got[1].PropID != binary.ID {
			t.Fatalf("got %+v", got)
		}
		c := got[0]
		// A resolved choice prop has a null yes/no answer; resolution_id is
		// what says it is resolved.
		if c.PropKind != ops.KindOneOf || c.Forecast != nil || c.Resolution != nil || c.ResolutionID == nil {
			t.Errorf("choice row = %+v", c)
		}
		if c.Score == nil || !fcClose(*c.Score, 0.5*(0.16+0.49+0.04+0.01)) {
			t.Errorf("score = %v", c.Score)
		}
		wantText := []string{"North", "South", "East", "West"}
		wantMine := []float64{0.4, 0.3, 0.2, 0.1}
		wantAvg := []float64{0.3, 0.3, 0.2, 0.2}
		wantOutcome := []bool{false, true, false, false}
		if len(c.Options) != 4 {
			t.Fatalf("options = %+v", c.Options)
		}
		for i, o := range c.Options {
			if o.OptionID != options[i].ID || o.Text != wantText[i] || o.Position != i ||
				o.Outcome == nil || *o.Outcome != wantOutcome[i] ||
				o.UserForecast == nil || *o.UserForecast != wantMine[i] ||
				o.CommunityAverage == nil || !fcClose(*o.CommunityAverage, wantAvg[i]) {
				t.Errorf("option %d = %+v", i, o)
			}
		}
		if len(got[1].Options) != 0 || got[1].Options == nil {
			t.Errorf("binary options = %#v", got[1].Options)
		}
	})

	t.Run("should respect the limit parameter", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		var props []testdb.Prop
		for i := range 5 {
			p := d.CreateProp(t, testdb.PropOpts{})
			d.CreateForecast(t, user.ID, p.ID, 0.5)
			d.CreateResolution(t, p.ID, true, testdb.ResolutionOpts{})
			fcSetResolutionUpdatedAt(t, d, p.ID, time.Now().Add(time.Duration(i)*time.Minute))
			props = append(props, p)
		}
		got, err := svc.ListRecentlyResolvedForecasts(ctx, caller(user), user.ID, 2)
		wantOK(t, err)
		if len(got) != 2 || got[0].PropID != props[4].ID || got[1].PropID != props[3].ID {
			t.Fatalf("limit 2 got %+v", fcForecastIDs(fcBare(got)))
		}
		// The default is three, and there is no upper bound.
		got, err = svc.ListRecentlyResolvedForecasts(ctx, caller(user), user.ID, ops.DefaultRecentlyResolvedLimit)
		wantOK(t, err)
		if len(got) != 3 || got[0].PropID != props[4].ID || got[2].PropID != props[2].ID {
			t.Fatalf("default limit got %d rows", len(got))
		}
		got, err = svc.ListRecentlyResolvedForecasts(ctx, caller(user), user.ID, 1000)
		wantOK(t, err)
		if len(got) != 5 {
			t.Fatalf("limit 1000 got %d rows", len(got))
		}
		for i := 1; i < len(got); i++ {
			if got[i].ResolutionUpdatedAt.After(*got[i-1].ResolutionUpdatedAt) {
				t.Errorf("not newest first at %d", i)
			}
		}
	})

	t.Run("leaves out voided props", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		answered := d.CreateProp(t, testdb.PropOpts{})
		voided := d.CreateProp(t, testdb.PropOpts{})
		voidedChoice, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, answered.ID, 0.5)
		d.CreateForecast(t, user.ID, voided.ID, 0.5)
		d.CreateChoiceForecast(t, user.ID, voidedChoice.ID, fcSeedProbs(options, 0.5, 0.5))
		d.CreateResolution(t, answered.ID, false, testdb.ResolutionOpts{})
		d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
		d.CreateVoidResolution(t, voidedChoice.ID, testdb.ResolutionOpts{})

		got, err := svc.ListRecentlyResolvedForecasts(ctx, caller(user), user.ID, 10)
		wantOK(t, err)
		if len(got) != 1 || got[0].PropID != answered.ID {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("a user with nothing resolved gets an empty list, never nil", func(t *testing.T) {
		got, err := svc.ListRecentlyResolvedForecasts(ctx, opstest.Anonymous, missingID, 3)
		wantOK(t, err)
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v", got)
		}
	})
}

// fcBare strips the options off, to reuse the VForecast helpers.
func fcBare(list []ops.ForecastWithOptions) []ops.VForecast {
	out := make([]ops.VForecast, len(list))
	for i, f := range list {
		out[i] = f.VForecast
	}
	return out
}

func TestGetPropsWithUserForecasts(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	find := func(list []ops.PropWithUserForecast, propID int64) *ops.PropWithUserForecast {
		for i := range list {
			if list[i].PropID == propID {
				return &list[i]
			}
		}
		return nil
	}

	t.Run("returns no options for a binary prop and option summaries for a choice prop", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		// Closed, so that the averages are given.
		competition := fcClosedCompetition(t, d)
		binaryProp := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{Text: "Binary prop " + uniqueName("b")})
		binaryForecast := d.CreateForecast(t, user.ID, binaryProp.ID, 0.7)
		choiceProp, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Green", "Blue"},
			testdb.PropOpts{CompetitionID: &competition.ID, Text: "Choice prop " + uniqueName("c")})
		choiceForecast := d.CreateChoiceForecast(t, user.ID, choiceProp.ID, fcSeedProbs(options, 0.6, 0.3, 0.1))

		got, err := svc.ListPropsWithUserForecasts(ctx, caller(user), user.ID, ops.ID(competition.ID))
		wantOK(t, err)
		if len(got) != 2 {
			t.Fatalf("got %d props", len(got))
		}
		binary := find(got, binaryProp.ID)
		if binary.PropKind != ops.KindBinary || binary.Options == nil || len(binary.Options) != 0 {
			t.Errorf("binary = %+v", binary)
		}
		// A number, not the numeric column's string.
		if binary.UserForecast == nil || *binary.UserForecast != 0.7 || binary.UserForecastID == nil || *binary.UserForecastID != binaryForecast.ID {
			t.Errorf("binary forecast = %v, id %v", binary.UserForecast, binary.UserForecastID)
		}
		if binary.CommunityAverage == nil || *binary.CommunityAverage != 0.7 {
			t.Errorf("binary community average = %v", binary.CommunityAverage)
		}
		choice := find(got, choiceProp.ID)
		if choice.PropKind != ops.KindOneOf || choice.UserForecast != nil || choice.UserForecastID == nil || *choice.UserForecastID != choiceForecast.ID {
			t.Errorf("choice = %+v", choice)
		}
		// The prop-level average is null for a choice prop: its averages are
		// per option.
		if choice.CommunityAverage != nil {
			t.Errorf("choice community average = %v, want null", *choice.CommunityAverage)
		}
		wantText := []string{"Red", "Green", "Blue"}
		want := []float64{0.6, 0.3, 0.1}
		if len(choice.Options) != 3 {
			t.Fatalf("options = %+v", choice.Options)
		}
		for i, o := range choice.Options {
			if o.Text != wantText[i] || o.UserForecast == nil || *o.UserForecast != want[i] ||
				o.CommunityAverage == nil || *o.CommunityAverage != want[i] || o.Outcome != nil {
				t.Errorf("option %d = %+v", i, o)
			}
		}
		if choice.CompetitionForecastsCloseDate == nil || choice.CompetitionForecastsCloseDate.Location() != time.UTC {
			t.Errorf("close date = %v", choice.CompetitionForecastsCloseDate)
		}
	})

	t.Run("the community average covers every visible forecast, the user's own included; the options carry the requested user's forecast, not the caller's", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		asker := d.CreateUser(t, testdb.UserOpts{})
		third := d.CreateUser(t, testdb.UserOpts{})
		// Closed: another user's forecast, and any average, is held back
		// while forecasting is open.
		competition := fcClosedCompetition(t, d)
		binary := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		unforecast := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		lonely := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, binary.ID, 0.2)
		d.CreateForecast(t, asker.ID, binary.ID, 0.4)
		d.CreateForecast(t, third.ID, binary.ID, 0.9)
		d.CreateForecast(t, asker.ID, unforecast.ID, 0.6)
		choice, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})
		d.CreateChoiceForecast(t, user.ID, choice.ID, fcSeedProbs(options, 0.1, 0.9))
		d.CreateChoiceForecast(t, asker.ID, choice.ID, fcSeedProbs(options, 0.5, 0.3))

		got, err := svc.ListPropsWithUserForecasts(ctx, caller(asker), user.ID, ops.ID(competition.ID))
		wantOK(t, err)
		if len(got) != 4 {
			t.Fatalf("got %d props", len(got))
		}
		b := find(got, binary.ID)
		if b.UserForecast == nil || *b.UserForecast != 0.2 || b.CommunityAverage == nil || !fcClose(*b.CommunityAverage, 0.5) {
			t.Errorf("binary = forecast %v average %v", b.UserForecast, b.CommunityAverage)
		}
		u := find(got, unforecast.ID)
		if u.UserForecast != nil || u.UserForecastID != nil || u.CommunityAverage == nil || *u.CommunityAverage != 0.6 {
			t.Errorf("not forecast by the user = %+v", u)
		}
		l := find(got, lonely.ID)
		if l.UserForecast != nil || l.UserForecastID != nil || l.CommunityAverage != nil {
			t.Errorf("forecast by nobody = %+v", l)
		}
		c := find(got, choice.ID)
		if *c.Options[0].UserForecast != 0.1 || *c.Options[1].UserForecast != 0.9 ||
			!fcClose(*c.Options[0].CommunityAverage, 0.3) || !fcClose(*c.Options[1].CommunityAverage, 0.6) {
			t.Errorf("choice options = %+v", c.Options)
		}

		// Anonymous sees the same public competition.
		anon, err := svc.ListPropsWithUserForecasts(ctx, opstest.Anonymous, user.ID, ops.ID(competition.ID))
		wantOK(t, err)
		if len(anon) != 4 || *find(anon, binary.ID).UserForecast != 0.2 {
			t.Errorf("anonymous got %d props", len(anon))
		}
	})

	t.Run("a null competition is the requested user's personal props, and only theirs", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		stranger := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		personal := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{})
		personalChoice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{UserID: &owner.ID})
		d.CreatePersonalProp(t, stranger.ID, testdb.PropOpts{})
		d.CreateProp(t, testdb.PropOpts{}) // ownerless, no competition: not personal
		forecast := d.CreateForecast(t, owner.ID, personal.ID, 0.35)
		d.CreateChoiceForecast(t, owner.ID, personalChoice.ID, fcSeedProbs(options, 0.25, 0.75))

		mine, err := svc.ListPropsWithUserForecasts(ctx, caller(owner), owner.ID, ops.NullID)
		wantOK(t, err)
		if len(mine) != 2 {
			t.Fatalf("owner got %d props, want their two", len(mine))
		}
		p := find(mine, personal.ID)
		if p.PropUserID == nil || *p.PropUserID != owner.ID || p.CompetitionID != nil ||
			*p.UserForecast != 0.35 || *p.UserForecastID != forecast.ID {
			t.Errorf("personal = %+v", p)
		}
		// Still open, so no average, though it could only be the owner's own.
		if p.CommunityAverage != nil {
			t.Errorf("personal average while open = %v", *p.CommunityAverage)
		}
		if c := find(mine, personalChoice.ID); len(c.Options) != 2 || *c.Options[1].UserForecast != 0.75 {
			t.Errorf("personal choice = %+v", c)
		}

		// operations.md 6.2 item 13: the filter is on the REQUESTED user, so a
		// site admin (whom row-level security hides nothing from) reads
		// anyone's personal props, forecasts included. Everyone else gets
		// nothing.
		asAdmin, err := svc.ListPropsWithUserForecasts(ctx, caller(siteAdmin), owner.ID, ops.NullID)
		wantOK(t, err)
		if len(asAdmin) != 2 || *find(asAdmin, personal.ID).UserForecast != 0.35 {
			t.Errorf("site admin got %d props", len(asAdmin))
		}
		for name, c := range map[string]*ops.Caller{"a stranger": caller(stranger), "anonymous": opstest.Anonymous} {
			got, err := svc.ListPropsWithUserForecasts(ctx, c, owner.ID, ops.NullID)
			wantOK(t, err)
			if got == nil || len(got) != 0 {
				t.Errorf("%s got %#v, want an empty list", name, got)
			}
		}
	})
}

func TestSaveChoiceForecastAndTheBinaryGuards(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("writes one row per option, then replaces them on a re-save", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})

		forecastID, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.6, 0.3, 0.1))
		wantOK(t, err)
		// The header belongs to the caller and carries no probability of its
		// own: the kind trigger insists on that for choice props.
		header := fcStoredHeader(t, d, forecastID)
		if header.UserID != user.ID || header.PropID != prop.ID || header.Forecast != nil {
			t.Fatalf("header = %+v", header)
		}
		if got := fcStoredOptions(t, d, forecastID); !fcSameOptions(got, options, 0.6, 0.3, 0.1) {
			t.Fatalf("options = %+v", got)
		}

		// now() is the transaction clock; leave it room to advance.
		time.Sleep(10 * time.Millisecond)

		second, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.2, 0.5, 0.3))
		wantOK(t, err)
		// Same header row, same number of children, new probabilities.
		if second != forecastID {
			t.Errorf("second save returned %d, want the same header %d", second, forecastID)
		}
		if got := fcStoredOptions(t, d, forecastID); !fcSameOptions(got, options, 0.2, 0.5, 0.3) {
			t.Errorf("options after re-save = %+v", got)
		}
		if n := fcCountForecasts(t, d, prop.ID); n != 1 {
			t.Errorf("%d header rows, want 1", n)
		}
		rewritten := fcStoredHeader(t, d, forecastID)
		if rewritten.Forecast != nil || !rewritten.UpdatedAt.After(header.UpdatedAt) {
			t.Errorf("header after re-save = %+v (was updated at %v)", rewritten, header.UpdatedAt)
		}
	})

	t.Run("does not hold any_of probabilities to a sum of 1", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		id, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.9, 0.8, 0.7))
		wantOK(t, err)
		if got := fcStoredOptions(t, d, id); !fcSameOptions(got, options, 0.9, 0.8, 0.7) {
			t.Errorf("options = %+v", got)
		}
		// Nor to anything else: all zero is a forecast too.
		_, err = svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0, 0, 0))
		wantOK(t, err)
	})

	t.Run("rejects a forecast that misses one of the prop's options, writing nothing", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.5, 0.5))
		opstest.WantError(t, err, ops.CodeValidation, "Missing probability for option "+itoa(options[2].ID))
		if n := fcCountForecasts(t, d, prop.ID); n != 0 {
			t.Errorf("%d header rows were written", n)
		}
	})

	t.Run("rejects a save once the competition's close date has passed", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})
		_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.5, 0.5))
		opstest.WantError(t, err, ops.CodeValidation, fcPastSave)
		if n := fcCountForecasts(t, d, prop.ID); n != 0 {
			t.Errorf("%d header rows were written", n)
		}
	})

	t.Run("createForecast refuses a choice prop before the trigger sees it", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.5})
		opstest.WantError(t, err, ops.CodeValidation, fcUsePerOption)
		if n := fcCountForecasts(t, d, prop.ID); n != 0 {
			t.Errorf("%d rows were written", n)
		}
	})

	t.Run("createForecast still accepts a binary prop", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		id, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.65})
		wantOK(t, err)
		h := fcStoredHeader(t, d, id)
		if h == nil || h.UserID != user.ID || h.PropID != prop.ID || h.Forecast == nil || *h.Forecast != 0.65 {
			t.Errorf("stored = %+v", h)
		}
	})
}

func TestForecastsGetUnforecastedProps(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("does not count a voided prop as owed", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		user := d.CreateUser(t, testdb.UserOpts{})
		competition := fcOpenCompetition(t, d)
		owed := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		voided := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})

		got, err := svc.ListUnforecastedProps(ctx, caller(admin), competition.ID, user.ID)
		wantOK(t, err)
		if !fcSameIDs(fcPropIDs(got), owed.ID) {
			t.Fatalf("got %v, want only %d", fcPropIDs(got), owed.ID)
		}
	})

	t.Run("lists the competition's props the user has no forecast row on; a choice header counts; a resolved prop is still owed", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		competition := fcOpenCompetition(t, d)
		elsewhere := fcOpenCompetition(t, d)
		open := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		done := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		resolved := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		othersOnly := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		choiceDone, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})
		choiceOwed, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &competition.ID})
		d.CreateCompetitionProp(t, elsewhere.ID, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, done.ID, 0.5)
		d.CreateForecast(t, other.ID, othersOnly.ID, 0.5)
		d.CreateChoiceForecast(t, user.ID, choiceDone.ID, fcSeedProbs(options, 0.5, 0.5))
		d.CreateResolution(t, resolved.ID, true, testdb.ResolutionOpts{})

		// Asked by someone else, and by nobody: any user id is accepted.
		for name, c := range map[string]*ops.Caller{"another user": caller(other), "anonymous": opstest.Anonymous} {
			got, err := svc.ListUnforecastedProps(ctx, c, competition.ID, user.ID)
			wantOK(t, err)
			if !fcSameIDs(fcPropIDs(got), open.ID, resolved.ID, othersOnly.ID, choiceOwed.ID) {
				t.Errorf("%s got %v", name, fcPropIDs(got))
			}
		}
		empty, err := svc.ListUnforecastedProps(ctx, caller(user), missingID, user.ID)
		wantOK(t, err)
		if empty == nil || len(empty) != 0 {
			t.Errorf("unknown competition = %#v, want an empty list", empty)
		}
	})
}

// forecasts.unit.test.ts ran against a mocked query builder. The cases that
// describe behaviour are ported here against the real database, under their
// names. Not ported, because they only asserted how the mock was called:
// none; the three "should handle database errors gracefully" cases are
// ported as the real database refusals each operation can meet.
func TestForecastsUnitTests(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("createForecast", func(t *testing.T) {
		t.Run("should create a forecast when competition is open", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			// No close date at all: an ownerless prop outside any competition.
			prop := d.CreateProp(t, testdb.PropOpts{})
			id, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.75})
			wantOK(t, err)
			if h := fcStoredHeader(t, d, id); h == nil || *h.Forecast != 0.75 || h.UserID != user.ID {
				t.Errorf("stored = %+v", h)
			}
		})
		t.Run("should reject forecast when competition has closed", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
			prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.75})
			opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
			if n := fcCountForecasts(t, d, prop.ID); n != 0 {
				t.Errorf("%d rows were written", n)
			}
		})
		t.Run("should allow forecast when close date is in the future", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(day)})
			prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.75})
			wantOK(t, err)
		})
		t.Run("should reject a forecast on a choice prop", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.75})
			opstest.WantError(t, err, ops.CodeValidation, fcUsePerOption)
		})
		t.Run("should handle database errors gracefully", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreateProp(t, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.4})
			wantOK(t, err)
			// A second forecast on the same prop: unique (prop_id, user_id).
			_, err = svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.6})
			opstest.WantError(t, err, ops.CodeDatabase, fcCreateFailed)
			if n := fcCountForecasts(t, d, prop.ID); n != 1 {
				t.Errorf("%d rows, want the first only", n)
			}
			// TRAP: a prop that does not exist skips the deadline and kind
			// checks; the insert goes ahead and the database refuses it.
			_, err = svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: missingID, Forecast: 0.6})
			opstest.WantError(t, err, ops.CodeDatabase, fcCreateFailed)
		})
	})

	t.Run("updateForecast", func(t *testing.T) {
		t.Run("should update forecast when competition is open", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreateProp(t, testdb.PropOpts{})
			f := d.CreateForecast(t, user.ID, prop.ID, 0.3)
			wantOK(t, svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.8), fcOnlyForecast))
			if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.8 {
				t.Errorf("stored = %v", *h.Forecast)
			}
		})
		t.Run("should reject update when forecast not found", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			// TRAP: the code is VALIDATION_ERROR, not NOT_FOUND.
			err := svc.UpdateForecast(ctx, caller(user), missingID, fcValue(0.8), fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
		})
		t.Run("should reject update when competition has closed", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			competition := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(-day)})
			prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
			f := d.CreateForecast(t, user.ID, prop.ID, 0.3)
			err := svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.8), fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
			if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.3 {
				t.Errorf("stored = %v, want it unchanged", *h.Forecast)
			}
		})
		t.Run("should reject an update to a choice prop's forecast", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
			f := d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.5, 0.5))
			err := svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.8), fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeValidation, fcUsePerOption)
			if h := fcStoredHeader(t, d, f.ID); h.Forecast != nil {
				t.Errorf("header forecast = %v, want it still null", *h.Forecast)
			}
		})

		// The three shape cases. The check comes before any database access,
		// so it answers the same for a forecast that does not exist.
		user := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		f := d.CreateForecast(t, user.ID, prop.ID, 0.3)
		shapes := []struct {
			name    string
			members []string
		}{
			{"should reject update with invalid columns", []string{"forecast", "user_id"}},
			{"should reject update with no forecast field", []string{"user_id"}},
			{"should reject update with empty object", []string{}},
		}
		for _, shape := range shapes {
			t.Run(shape.name, func(t *testing.T) {
				for _, id := range []int64{f.ID, missingID} {
					err := svc.UpdateForecast(ctx, caller(user), id, fcValue(0.9), shape.members)
					opstest.WantError(t, err, ops.CodeUnauthorized, "Unauthorized")
				}
				err := svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.9), nil)
				opstest.WantError(t, err, ops.CodeUnauthorized, "Unauthorized")
				if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.3 {
					t.Errorf("stored = %v, want it unchanged", *h.Forecast)
				}
			})
		}
		t.Run("a body that repeats the one member is still exactly one member", func(t *testing.T) {
			wantOK(t, svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.35), []string{"forecast", "forecast"}))
			if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.35 {
				t.Errorf("stored = %v", *h.Forecast)
			}
		})

		t.Run("should handle database errors gracefully", func(t *testing.T) {
			// operations.md 6.3 item 21: null is accepted for the one key and
			// reaches the database, where the kind trigger refuses it.
			err := svc.UpdateForecast(ctx, caller(user), f.ID, ops.ForecastUpdate{Forecast: ops.Null[float64]()}, fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeDatabase, fcUpdateFailed)
			if h := fcStoredHeader(t, d, f.ID); h.Forecast == nil || *h.Forecast != 0.35 {
				t.Errorf("stored = %v, want it unchanged", h.Forecast)
			}
		})
	})

	t.Run("saveChoiceForecast", func(t *testing.T) {
		t.Run("should reject a caller who is not logged in", func(t *testing.T) {
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
			_, err := svc.SaveChoiceForecast(ctx, opstest.Anonymous, prop.ID, fcSave(options, 0.5, 0.5))
			opstest.WantError(t, err, ops.CodeUnauthorized, fcLoggedInToSay)
		})
		t.Run("should reject a prop that does not exist", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			_, err := svc.SaveChoiceForecast(ctx, caller(user), missingID, ops.ChoiceForecastSave{})
			opstest.WantError(t, err, ops.CodeNotFound, fcPropNotFound)
		})
		t.Run("should reject a binary prop", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreateProp(t, testdb.PropOpts{})
			_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, ops.ChoiceForecastSave{})
			opstest.WantError(t, err, ops.CodeValidation, fcYesNoInstead)
			// The kind is judged before the deadline.
			closed := d.CreatePersonalProp(t, user.ID, testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
			_, err = svc.SaveChoiceForecast(ctx, caller(user), closed.ID, ops.ChoiceForecastSave{})
			opstest.WantError(t, err, ops.CodeValidation, fcYesNoInstead)
		})
		t.Run("should reject a forecast past the close date", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
				testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-time.Minute))})
			// The deadline is judged before the probabilities: these are bad too.
			_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.9, 0.9))
			opstest.WantError(t, err, ops.CodeValidation, fcPastSave)
		})
		t.Run("should surface the validator's message when one_of probabilities do not sum to 1", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
			_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.5, 0.4))
			opstest.WantError(t, err, ops.CodeValidation, fcMustSumTo100)
			if n := fcCountForecasts(t, d, prop.ID); n != 0 {
				t.Errorf("%d rows were written", n)
			}
		})
		t.Run("should surface the validator's message when an option has no probability", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
			_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0.5))
			opstest.WantError(t, err, ops.CodeValidation, "Missing probability for option "+itoa(options[1].ID))
		})
		t.Run("should upsert a null-forecast header and replace the option rows", func(t *testing.T) {
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
			seeded := d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.1, 0.2))
			// Given in the other order: stored per option id all the same.
			id, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, ops.ChoiceForecastSave{Probabilities: []ops.OptionProbability{
				{OptionID: options[1].ID, Probability: 0.8}, {OptionID: options[0].ID, Probability: 0.7},
			}})
			wantOK(t, err)
			if id != seeded.ID {
				t.Errorf("returned %d, want the existing header %d", id, seeded.ID)
			}
			if got := fcStoredOptions(t, d, id); !fcSameOptions(got, options, 0.7, 0.8) {
				t.Errorf("options = %+v", got)
			}
			if h := fcStoredHeader(t, d, id); h.Forecast != nil {
				t.Errorf("header forecast = %v", *h.Forecast)
			}
		})
		t.Run("should handle database errors gracefully", func(t *testing.T) {
			// A prop the caller can see but may not forecast cannot be made
			// with a choice prop (visibility and the insert policy agree), so
			// the reachable database refusal is a failure of the transaction
			// itself: a cancelled context.
			user := d.CreateUser(t, testdb.UserOpts{})
			prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
			cancelled, cancel := fcCancelled()
			defer cancel()
			_, err := svc.SaveChoiceForecast(cancelled, caller(user), prop.ID, fcSave(options, 0.5, 0.5))
			opstest.WantError(t, err, ops.CodeDatabase, "Failed to save forecast")
		})
	})
}

func TestSaveChoiceForecastValidation(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := d.CreateUser(t, testdb.UserOpts{})
	oneOf, o := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C"}, testdb.PropOpts{})
	anyOf, a := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B", "C"}, testdb.PropOpts{})
	_, foreign := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"X", "Y"}, testdb.PropOpts{})
	p := func(optionID int64, probability float64) ops.OptionProbability {
		return ops.OptionProbability{OptionID: optionID, Probability: probability}
	}

	// A good forecast first, so every refusal below can be shown to leave it
	// alone: the save is one transaction.
	oneOfID, err := svc.SaveChoiceForecast(ctx, caller(user), oneOf.ID, fcSave(o, 0.2, 0.3, 0.5))
	wantOK(t, err)
	anyOfID, err := svc.SaveChoiceForecast(ctx, caller(user), anyOf.ID, fcSave(a, 0.2, 0.3, 0.5))
	wantOK(t, err)

	cases := []struct {
		name   string
		propID int64
		given  []ops.OptionProbability
		want   string
	}{
		{"every message, in order of discovery, joined with a semicolon", oneOf.ID,
			[]ops.OptionProbability{p(foreign[0].ID, 0.5), p(o[0].ID, 1.5), p(o[0].ID, 0.1)},
			"Unknown option " + itoa(foreign[0].ID) + "; Option " + itoa(o[0].ID) + " appears more than once; " +
				"Missing probability for option " + itoa(o[1].ID) + "; Missing probability for option " + itoa(o[2].ID) + "; " + fcBetween0And1},
		{"an empty list is missing every option", anyOf.ID, []ops.OptionProbability{},
			"Missing probability for option " + itoa(a[0].ID) + "; Missing probability for option " + itoa(a[1].ID) +
				"; Missing probability for option " + itoa(a[2].ID)},
		{"a negative probability", anyOf.ID, fcProbs(a, -0.1, 0.5, 0.5), fcBetween0And1},
		{"a probability above one, said once however many", anyOf.ID, fcProbs(a, 1.1, 2, 3), fcBetween0And1},
		{"not a number", anyOf.ID, fcProbs(a, math.NaN(), 0.5, 0.5), fcBetween0And1},
		{"infinite", anyOf.ID, fcProbs(a, math.Inf(1), 0.5, 0.5), fcBetween0And1},
		{"the sum rule is not reported on top of another error", oneOf.ID, fcProbs(o, 1.5, 0.5, 0.5), fcBetween0And1},
		{"one_of summing to less than 1", oneOf.ID, fcProbs(o, 0.2, 0.3, 0.4), fcMustSumTo100},
		{"one_of summing to more than 1", oneOf.ID, fcProbs(o, 0.5, 0.5, 0.5), fcMustSumTo100},
		{"one_of just outside the tolerance", oneOf.ID, fcProbs(o, 0.2, 0.3, 0.5+2e-6), fcMustSumTo100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := svc.SaveChoiceForecast(ctx, caller(user), c.propID, ops.ChoiceForecastSave{Probabilities: c.given})
			opstest.WantError(t, err, ops.CodeValidation, c.want)
		})
	}
	t.Run("a refused save leaves the previous forecast intact", func(t *testing.T) {
		if got := fcStoredOptions(t, d, oneOfID); !fcSameOptions(got, o, 0.2, 0.3, 0.5) {
			t.Errorf("one_of options = %+v", got)
		}
		if got := fcStoredOptions(t, d, anyOfID); !fcSameOptions(got, a, 0.2, 0.3, 0.5) {
			t.Errorf("any_of options = %+v", got)
		}
	})
	t.Run("one_of inside the tolerance is accepted, as are the bounds 0 and 1", func(t *testing.T) {
		_, err := svc.SaveChoiceForecast(ctx, caller(user), oneOf.ID, fcSave(o, 0.2, 0.3, 0.5+5e-7))
		wantOK(t, err)
		_, err = svc.SaveChoiceForecast(ctx, caller(user), oneOf.ID, fcSave(o, 0, 1, 0))
		wantOK(t, err)
		_, err = svc.SaveChoiceForecast(ctx, caller(user), anyOf.ID, fcSave(a, 1, 1, 1))
		wantOK(t, err)
	})
	t.Run("a save that fails in the database after deleting the old rows rolls the delete back", func(t *testing.T) {
		before := fcStoredOptions(t, d, anyOfID)
		// Valid as far as the validator can tell, but the transaction is
		// cancelled under it.
		cancelled, cancel := fcCancelled()
		defer cancel()
		_, err := svc.SaveChoiceForecast(cancelled, caller(user), anyOf.ID, fcSave(a, 0.1, 0.1, 0.1))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to save forecast")
		after := fcStoredOptions(t, d, anyOfID)
		if len(after) != len(before) || after[0] != before[0] {
			t.Errorf("options changed: %+v -> %+v", before, after)
		}
	})
}

// tests/integration/user-actions-rls.integration.test.ts, the forecast cases.
func TestForecastUserActionsUnderRowLevelSecurity(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("a reader in a public competition", func(t *testing.T) {
		t.Run("creates and updates a forecast", func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			comp := fcOpenCompetition(t, d)
			prop := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
			id, err := svc.CreateForecast(ctx, caller(reader), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
			wantOK(t, err)
			wantOK(t, svc.UpdateForecast(ctx, caller(reader), id, fcValue(0.6), fcOnlyForecast))
			if h := fcStoredHeader(t, d, id); *h.Forecast != 0.6 || h.UserID != reader.ID {
				t.Errorf("stored = %+v", h)
			}
		})
		t.Run("saves a forecast on a choice prop, then changes it", func(t *testing.T) {
			reader := d.CreateUser(t, testdb.UserOpts{})
			comp := fcOpenCompetition(t, d)
			prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, testdb.PropOpts{CompetitionID: &comp.ID})
			id, err := svc.SaveChoiceForecast(ctx, caller(reader), prop.ID, fcSave(options, 0.7, 0.3))
			wantOK(t, err)
			_, err = svc.SaveChoiceForecast(ctx, caller(reader), prop.ID, fcSave(options, 0.4, 0.6))
			wantOK(t, err)
			if got := fcStoredOptions(t, d, id); !fcSameOptions(got, options, 0.4, 0.6) {
				t.Errorf("options = %+v", got)
			}
		})
	})

	t.Run("a forecaster in a private competition", func(t *testing.T) {
		deadlines := testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(7 * day)), ResolutionDueDate: testdb.Ptr(time.Now().Add(30 * day))}
		t.Run("creates and updates a forecast", func(t *testing.T) {
			member := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			prop := d.CreateCompetitionProp(t, comp.ID, deadlines)
			id, err := svc.CreateForecast(ctx, caller(member), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
			wantOK(t, err)
			wantOK(t, svc.UpdateForecast(ctx, caller(member), id, fcValue(0.6), fcOnlyForecast))
			if h := fcStoredHeader(t, d, id); *h.Forecast != 0.6 {
				t.Errorf("stored = %v", *h.Forecast)
			}
		})
		t.Run("saves a choice forecast", func(t *testing.T) {
			member := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			opts := deadlines
			opts.CompetitionID = &comp.ID
			prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"Red", "Blue"}, opts)
			id, err := svc.SaveChoiceForecast(ctx, caller(member), prop.ID, fcSave(options, 0.7, 0.2))
			wantOK(t, err)
			if got := fcStoredOptions(t, d, id); !fcSameOptions(got, options, 0.7, 0.2) {
				t.Errorf("options = %+v", got)
			}
		})
	})

	t.Run("a prop whose own deadline has passed", func(t *testing.T) {
		// A private competition has no close date of its own; each prop
		// carries one, and the views' competition_forecasts_close_date is
		// COALESCE(prop deadline, competition close date).
		past := func() testdb.PropOpts {
			return testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day)), ResolutionDueDate: testdb.Ptr(time.Now().Add(30 * day))}
		}
		t.Run("refuses a new forecast, a changed one and a choice forecast", func(t *testing.T) {
			member := d.CreateUser(t, testdb.UserOpts{})
			comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
			d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
			closed := d.CreateCompetitionProp(t, comp.ID, past())
			alreadyForecast := d.CreateCompetitionProp(t, comp.ID, past())
			existing := d.CreateForecast(t, member.ID, alreadyForecast.ID, 0.5)
			opts := past()
			opts.CompetitionID = &comp.ID
			closedChoice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Red", "Blue"}, opts)

			_, err := svc.CreateForecast(ctx, caller(member), ops.ForecastCreate{PropID: closed.ID, Forecast: 0.3})
			opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
			err = svc.UpdateForecast(ctx, caller(member), existing.ID, fcValue(0.9), fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
			_, err = svc.SaveChoiceForecast(ctx, caller(member), closedChoice.ID, fcSave(options, 0.5, 0.5))
			opstest.WantError(t, err, ops.CodeValidation, fcPastSave)
			if h := fcStoredHeader(t, d, existing.ID); *h.Forecast != 0.5 {
				t.Errorf("stored = %v, want it unchanged", *h.Forecast)
			}
		})
		t.Run("refuses a forecast on a personal prop past its deadline", func(t *testing.T) {
			owner := d.CreateUser(t, testdb.UserOpts{})
			prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
			_, err := svc.CreateForecast(ctx, caller(owner), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
			opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
		})
	})

	t.Run("a reader with personal props forecasts their own, and nobody else can", func(t *testing.T) {
		// The forecast step of "creates, forecasts, edits, resolves,
		// unresolves and deletes a yes/no prop" (the rest is with the props
		// and resolutions tests).
		owner := d.CreateUser(t, testdb.UserOpts{})
		stranger := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(day))})
		id, err := svc.CreateForecast(ctx, caller(owner), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
		wantOK(t, err)
		wantOK(t, svc.UpdateForecast(ctx, caller(owner), id, fcValue(0.45), fcOnlyForecast))
		// The stranger cannot see the prop: the checks are skipped and the
		// insert policy refuses.
		_, err = svc.CreateForecast(ctx, caller(stranger), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
		opstest.WantError(t, err, ops.CodeDatabase, fcCreateFailed)
		err = svc.UpdateForecast(ctx, caller(stranger), id, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
		if h := fcStoredHeader(t, d, id); *h.Forecast != 0.45 {
			t.Errorf("stored = %v", *h.Forecast)
		}
	})

	t.Run("the forecast is always the caller's, a site admin's included", func(t *testing.T) {
		// The old createForecast took forecast.user_id from the request; the
		// admin_all_access policy then let a site admin forecast in anyone's
		// name (operations.md 4.3, "createForecast, user_id != self"). That
		// row cannot be expressed any more: ForecastCreate has no user member.
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		id, err := svc.CreateForecast(ctx, caller(siteAdmin), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.3})
		wantOK(t, err)
		if h := fcStoredHeader(t, d, id); h.UserID != siteAdmin.ID {
			t.Errorf("forecast belongs to %d, want the caller %d", h.UserID, siteAdmin.ID)
		}
		choice, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		cid, err := svc.SaveChoiceForecast(ctx, caller(siteAdmin), choice.ID, fcSave(options, 0.5, 0.5))
		wantOK(t, err)
		if h := fcStoredHeader(t, d, cid); h.UserID != siteAdmin.ID {
			t.Errorf("choice forecast belongs to %d", h.UserID)
		}
	})
}

func TestCreateForecastRefusals(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("anonymous gets the signed-out message", func(t *testing.T) {
		prop := d.CreateProp(t, testdb.PropOpts{})
		_, err := svc.CreateForecast(ctx, opstest.Anonymous, ops.ForecastCreate{PropID: prop.ID, Forecast: 0.5})
		opstest.WantError(t, err, ops.CodeUnauthorized, fcSignedOut)
		if n := fcCountForecasts(t, d, prop.ID); n != 0 {
			t.Errorf("%d rows were written", n)
		}
	})

	t.Run("TRAP: a prop the caller cannot see skips both checks and is refused by the database", func(t *testing.T) {
		outsider := d.CreateUser(t, testdb.UserOpts{})
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		// Past its deadline AND a choice prop: neither message is given,
		// because the prop was never seen.
		closed := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
		choice, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &comp.ID})
		for _, propID := range []int64{closed.ID, choice.ID} {
			_, err := svc.CreateForecast(ctx, caller(outsider), ops.ForecastCreate{PropID: propID, Forecast: 0.5})
			opstest.WantError(t, err, ops.CodeDatabase, fcCreateFailed)
			if n := fcCountForecasts(t, d, propID); n != 0 {
				t.Errorf("%d rows were written", n)
			}
		}
	})

	t.Run("the deadline is judged before the kind", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, _ := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
			testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
		_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.5})
		opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
	})

	// CHANGED ON PURPOSE (was "a value outside 0 to 1 is not checked here;
	// the database decides", which pinned 1.5, -0.25 and NaN being stored):
	// the column has no CHECK, so the operation refuses them itself. The
	// full table is TestForecastValuesMustBeProbabilities.
	t.Run("a value outside 0 to 1 is refused before the database sees it", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		for _, value := range []float64{1.5, -0.25, math.NaN()} {
			prop := d.CreateProp(t, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: value})
			opstest.WantError(t, err, ops.CodeValidation, fcOutOfRange)
			if n := fcCountForecasts(t, d, prop.ID); n != 0 {
				t.Errorf("%v: %d rows were written", value, n)
			}
		}
	})
}

func TestUpdateForecastRefusalsAndNoOps(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("anonymous gets the signed-out message, before the shape check", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		f := d.CreateForecast(t, user.ID, d.CreateProp(t, testdb.PropOpts{}).ID, 0.3)
		err := svc.UpdateForecast(ctx, opstest.Anonymous, f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeUnauthorized, fcSignedOut)
		err = svc.UpdateForecast(ctx, opstest.Anonymous, f.ID, fcValue(0.9), []string{})
		opstest.WantError(t, err, ops.CodeUnauthorized, fcSignedOut)
	})

	// CHANGED ON PURPOSE (was "TRAP: someone else's visible forecast is a
	// silent success that changes nothing"): while a prop takes forecasts
	// nobody else's on it is visible, and once they are, the deadline or the
	// resolution refuses the change.
	t.Run("someone else's forecast is not found while open and closed after, and never changes", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		f := d.CreateForecast(t, owner.ID, prop.ID, 0.3)
		err := svc.UpdateForecast(ctx, caller(other), f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
		fcSetDue(t, d, prop.ID, time.Now().Add(-day))
		err = svc.UpdateForecast(ctx, caller(other), f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
		if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.3 || h.UserID != owner.ID {
			t.Errorf("stored = %+v, want it untouched", h)
		}
	})

	t.Run("a site admin really does change someone else's forecast", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		f := d.CreateForecast(t, owner.ID, d.CreateProp(t, testdb.PropOpts{}).ID, 0.3)
		wantOK(t, svc.UpdateForecast(ctx, caller(siteAdmin), f.ID, fcValue(0.9), fcOnlyForecast))
		if h := fcStoredHeader(t, d, f.ID); *h.Forecast != 0.9 || h.UserID != owner.ID {
			t.Errorf("stored = %+v, want the value changed and the owner kept", h)
		}
	})

	t.Run("a forecast on a prop the caller cannot see is 'Forecast not found', a VALIDATION_ERROR", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		outsider := d.CreateUser(t, testdb.UserOpts{})
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
		f := d.CreateForecast(t, member.ID, d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{}).ID, 0.3)
		err := svc.UpdateForecast(ctx, caller(outsider), f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
	})

	t.Run("the deadline is judged before the kind", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
			testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
		f := d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.5, 0.5))
		err := svc.UpdateForecast(ctx, caller(user), f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
	})
}

// tests/integration/choice-props-rls.integration.test.ts, the two
// forecast_options cases: the policies the choice-forecast operation rests
// on, exercised as app_user, and then what the operation makes of them.
func TestForecastOptionsRowLevelSecurity(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	// as runs fn as userID on the non-owner pool.
	as := func(t *testing.T, userID int64, fn func(tx pgx.Tx) error) error {
		t.Helper()
		return d.App.WithRLS(ctx, db.User(userID), fn)
	}
	visible := func(t *testing.T, userID, forecastID int64) (n int) {
		t.Helper()
		wantOK(t, as(t, userID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM forecast_options WHERE forecast_id = $1`, forecastID).Scan(&n)
		}))
		return n
	}
	affected := func(t *testing.T, userID int64, sql string, args ...any) (n int64) {
		t.Helper()
		wantOK(t, as(t, userID, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, sql, args...)
			n = tag.RowsAffected()
			return err
		}))
		return n
	}
	// The server never updates forecast_options (a save deletes and
	// reinserts), so app_user holds no UPDATE on it: refused for everyone,
	// before any policy is consulted.
	noUpdate := func(t *testing.T, userID, forecastID int64) {
		t.Helper()
		err := as(t, userID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE forecast_options SET probability = 1 WHERE forecast_id = $1`, forecastID)
			return err
		})
		if !db.IsRLSRefusal(err) || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("update by %d: %v, want permission denied", userID, err)
		}
	}

	t.Run("refuses forecast_options writes onto another user's forecast", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		forecast := d.CreateChoiceForecast(t, owner.ID, prop.ID, fcSeedProbs(options, 0.3, 0.7))

		// The prop is public, so once it is closed other may read the
		// forecast's options...
		if n := visible(t, other.ID, forecast.ID); n != 0 {
			t.Fatalf("other sees %d option rows while the prop is open, want 0", n)
		}
		fcSetDue(t, d, prop.ID, time.Now().Add(-day))
		if n := visible(t, other.ID, forecast.ID); n != 2 {
			t.Fatalf("other sees %d option rows, want 2", n)
		}
		// ...but may not add a row to it.
		err := as(t, other.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO forecast_options (forecast_id, prop_id, option_id, probability) VALUES ($1, $2, $3, 1)`,
				forecast.ID, prop.ID, options[0].ID)
			return err
		})
		if !db.IsRLSRefusal(err) {
			t.Fatalf("insert error = %v, want a row-level security refusal", err)
		}
		// Nor update one (no privilege at all) or delete one (no row
		// satisfies the USING clause).
		noUpdate(t, other.ID, forecast.ID)
		if n := affected(t, other.ID, `DELETE FROM forecast_options WHERE forecast_id = $1`, forecast.ID); n != 0 {
			t.Errorf("delete touched %d rows", n)
		}

		// Through the operation, with the prop open again: other's save makes
		// other's own forecast and leaves the owner's alone.
		fcSetDue(t, d, prop.ID, time.Now().Add(day))
		id, err := svc.SaveChoiceForecast(ctx, caller(other), prop.ID, fcSave(options, 0.9, 0.1))
		wantOK(t, err)
		if id == forecast.ID {
			t.Fatal("the save reused the owner's header")
		}
		if got := fcStoredOptions(t, d, forecast.ID); !fcSameOptions(got, options, 0.3, 0.7) {
			t.Errorf("owner's options = %+v", got)
		}
	})

	t.Run("lets private-competition members read each other's forecast_options without writing them", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		otherMember := d.CreateUser(t, testdb.UserOpts{})
		sysAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		outsider := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, compAdmin.ID, testdb.RoleAdmin)
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		d.AddMember(t, competition.ID, otherMember.ID, testdb.RoleForecaster)
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"},
			testdb.PropOpts{CompetitionID: &competition.ID, NoCategory: true, ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
		forecast := d.CreateChoiceForecast(t, forecaster.ID, prop.ID, fcSeedProbs(options, 0.25, 0.75))

		for name, u := range map[string]testdb.User{"another member": otherMember, "the competition admin": compAdmin, "the forecaster": forecaster, "a site admin": sysAdmin} {
			if n := visible(t, u.ID, forecast.ID); n != 2 {
				t.Errorf("%s sees %d option rows, want 2", name, n)
			}
			// And through the read operation: the forecaster's probabilities.
			got, err := svc.ListPropsWithUserForecasts(ctx, caller(u), forecaster.ID, ops.ID(competition.ID))
			wantOK(t, err)
			if len(got) != 1 || len(got[0].Options) != 2 || *got[0].Options[0].UserForecast != 0.25 || *got[0].Options[1].UserForecast != 0.75 {
				t.Errorf("%s reads %+v", name, got)
			}
		}
		if n := visible(t, outsider.ID, forecast.ID); n != 0 {
			t.Errorf("a non-member sees %d option rows", n)
		}
		// Reading another member's forecast is not permission to edit it,
		// not even for the competition admin, whose reach stops at the prop.
		for _, actor := range []testdb.User{otherMember, compAdmin} {
			noUpdate(t, actor.ID, forecast.ID)
			if n := affected(t, actor.ID, `DELETE FROM forecast_options WHERE forecast_id = $1`, forecast.ID); n != 0 {
				t.Errorf("delete by %d touched %d rows", actor.ID, n)
			}
		}
		if got := fcStoredOptions(t, d, forecast.ID); !fcSameOptions(got, options, 0.25, 0.75) {
			t.Errorf("stored = %+v", got)
		}
	})
}

// A private competition's forecasts through row-level security: members see
// each other's once the props are closed or settled; a non-member and an
// anonymous caller see nothing in any read, and cannot forecast.
func TestForecastsOfAPrivateCompetitionAreHiddenFromNonMembers(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	outsider := d.CreateUser(t, testdb.UserOpts{})
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	comp := privateRunBy(t, d, admin)
	d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
	binary := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	owed := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	// Closed, as binary is settled, so that members may read each other's.
	choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
		testdb.PropOpts{CompetitionID: &comp.ID, ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
	f := d.CreateForecast(t, member.ID, binary.ID, 0.2)
	cf := d.CreateChoiceForecast(t, member.ID, choice.ID, fcSeedProbs(options, 0.5, 0.5))
	d.CreateResolution(t, binary.ID, true, testdb.ResolutionOpts{})

	type seen struct{ forecasts, byProp, withForecasts, unforecasted, recent int }
	look := func(t *testing.T, c *ops.Caller) seen {
		t.Helper()
		var s seen
		list, err := svc.ListForecasts(ctx, c, ops.ForecastFilter{Competition: testdb.Ptr(ops.ID(comp.ID))})
		wantOK(t, err)
		s.forecasts = len(list)
		list, err = svc.ListForecasts(ctx, c, ops.ForecastFilter{PropID: &binary.ID})
		wantOK(t, err)
		s.byProp = len(list)
		with, err := svc.ListPropsWithUserForecasts(ctx, c, member.ID, ops.ID(comp.ID))
		wantOK(t, err)
		s.withForecasts = len(with)
		un, err := svc.ListUnforecastedProps(ctx, c, comp.ID, member.ID)
		wantOK(t, err)
		s.unforecasted = len(un)
		recent, err := svc.ListRecentlyResolvedForecasts(ctx, c, member.ID, 10)
		wantOK(t, err)
		s.recent = len(recent)
		return s
	}
	everything := seen{forecasts: 2, byProp: 1, withForecasts: 3, unforecasted: 1, recent: 1}
	for name, c := range map[string]*ops.Caller{
		"the forecaster": caller(member), "the competition admin": caller(admin), "a site admin": caller(siteAdmin),
	} {
		if got := look(t, c); got != everything {
			t.Errorf("%s sees %+v, want %+v", name, got, everything)
		}
	}
	for name, c := range map[string]*ops.Caller{"a non-member": caller(outsider), "anonymous": opstest.Anonymous} {
		if got := look(t, c); got != (seen{}) {
			t.Errorf("%s sees %+v, want nothing", name, got)
		}
	}
	// CHANGED ON PURPOSE (was: "no view applies to these reads", with the
	// bearer site admin seeing everything): every one of these reads is now
	// in the caller's view, so a site admin's bearer token (the member view)
	// gets nothing from a private competition they are not a member of,
	// while a member's bearer token still gets it all.
	if got := look(t, opstest.BearerCaller(siteAdmin, ops.ScopeRead)); got != (seen{}) {
		t.Errorf("a site admin's bearer token sees %+v, want nothing", got)
	}
	if got := look(t, opstest.BearerCaller(member, ops.ScopeRead)); got != everything {
		t.Errorf("a member's bearer token sees %+v, want %+v", got, everything)
	}

	t.Run("a non-member cannot forecast", func(t *testing.T) {
		_, err := svc.CreateForecast(ctx, caller(outsider), ops.ForecastCreate{PropID: owed.ID, Forecast: 0.5})
		opstest.WantError(t, err, ops.CodeDatabase, fcCreateFailed)
		_, err = svc.SaveChoiceForecast(ctx, caller(outsider), choice.ID, fcSave(options, 0.5, 0.5))
		opstest.WantError(t, err, ops.CodeNotFound, fcPropNotFound)
		err = svc.UpdateForecast(ctx, caller(outsider), f.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
		if n := fcCountForecasts(t, d, owed.ID); n != 0 {
			t.Errorf("%d rows were written", n)
		}
		if got := fcStoredOptions(t, d, cf.ID); !fcSameOptions(got, options, 0.5, 0.5) {
			t.Errorf("the member's choice forecast changed: %+v", got)
		}
	})
}

func TestListForecasts(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	ann := d.CreateUser(t, testdb.UserOpts{Name: "Ann " + uniqueName("a")})
	bob := d.CreateUser(t, testdb.UserOpts{Name: "Bob " + uniqueName("b")})
	sports := d.CreateCategory(t, uniqueName("sports"))
	comp := fcOpenCompetition(t, d)
	other := fcOpenCompetition(t, d)

	yes := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{CategoryID: &sports.ID})
	no := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	// Closed and unsettled: while open, Ann's forecasts on them would be held
	// back from Bob (TestForecastsAreHeldBackUntilForecastingCloses).
	closed := testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))}
	open := d.CreateCompetitionProp(t, comp.ID, closed)
	voided := d.CreateCompetitionProp(t, other.ID, testdb.PropOpts{})
	choice, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &other.ID})
	loose := d.CreateProp(t, closed) // ownerless, no competition

	fYes := d.CreateForecast(t, ann.ID, yes.ID, 0.9)
	fNo := d.CreateForecast(t, ann.ID, no.ID, 0.6)
	fOpen := d.CreateForecast(t, ann.ID, open.ID, 0.5)
	fVoided := d.CreateForecast(t, ann.ID, voided.ID, 0.4)
	fChoice := d.CreateChoiceForecast(t, ann.ID, choice.ID, fcSeedProbs(options, 0.75, 0.25))
	fLoose := d.CreateForecast(t, ann.ID, loose.ID, 0.3)
	bYes := d.CreateForecast(t, bob.ID, yes.ID, 0.2)
	bLoose := d.CreateForecast(t, bob.ID, loose.ID, 0.1)
	// Ann's on a prop still open: in none of Bob's lists below.
	fHeldBack := d.CreateForecast(t, ann.ID, d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{}).ID, 0.8)
	d.CreateResolution(t, yes.ID, true, testdb.ResolutionOpts{})
	d.CreateResolution(t, no.ID, false, testdb.ResolutionOpts{})
	d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
	d.CreateChoiceResolution(t, choice.ID, fcOutcomes(options, true, false), testdb.ResolutionOpts{})
	all := []int64{fYes.ID, fNo.ID, fOpen.ID, fVoided.ID, fChoice.ID, fLoose.ID, bYes.ID, bLoose.ID}

	tr, fa := true, false
	list := func(t *testing.T, f ops.ForecastFilter) []ops.VForecast {
		t.Helper()
		got, err := svc.ListForecasts(ctx, caller(bob), f)
		wantOK(t, err)
		if got == nil {
			t.Fatal("nil list")
		}
		return got
	}
	null := testdb.Ptr(ops.NullID)
	in := func(id int64) *ops.NullableID { return testdb.Ptr(ops.ID(id)) }

	filters := []struct {
		name   string
		filter ops.ForecastFilter
		want   []int64
	}{
		{"no filter: every forecast on a visible prop that is closed or settled, whoever made it", ops.ForecastFilter{}, all},
		{"user_id", ops.ForecastFilter{UserID: &bob.ID}, []int64{bYes.ID, bLoose.ID}},
		{"user_id of somebody else", ops.ForecastFilter{UserID: &ann.ID}, []int64{fYes.ID, fNo.ID, fOpen.ID, fVoided.ID, fChoice.ID, fLoose.ID}},
		{"competition_id", ops.ForecastFilter{Competition: in(comp.ID)}, []int64{fYes.ID, fNo.ID, fOpen.ID, bYes.ID}},
		{"competition_id null: props with no competition", ops.ForecastFilter{Competition: null}, []int64{fLoose.ID, bLoose.ID}},
		{"prop_id", ops.ForecastFilter{PropID: &yes.ID}, []int64{fYes.ID, bYes.ID}},
		{"resolution true", ops.ForecastFilter{Resolution: []*bool{&tr}}, []int64{fYes.ID, bYes.ID}},
		{"resolution false", ops.ForecastFilter{Resolution: []*bool{&fa}}, []int64{fNo.ID}},
		{"resolution true or false", ops.ForecastFilter{Resolution: []*bool{&tr, &fa}}, []int64{fYes.ID, bYes.ID, fNo.ID}},
		// TRAP: the filter is on the yes/no column, so a resolved choice prop
		// and a void count as null beside the truly unresolved.
		{"resolution null: unresolved, AND resolved choice props, AND voids", ops.ForecastFilter{Resolution: []*bool{nil}},
			[]int64{fOpen.ID, fVoided.ID, fChoice.ID, fLoose.ID, bLoose.ID}},
		{"resolution false or null", ops.ForecastFilter{Resolution: []*bool{&fa, nil}},
			[]int64{fNo.ID, fOpen.ID, fVoided.ID, fChoice.ID, fLoose.ID, bLoose.ID}},
		{"resolution true, false or null is everything", ops.ForecastFilter{Resolution: []*bool{&tr, nil, &fa}}, all},
		{"an empty resolution list matches nothing", ops.ForecastFilter{Resolution: []*bool{}}, nil},
		{"user_id and competition_id", ops.ForecastFilter{UserID: &ann.ID, Competition: in(other.ID)}, []int64{fVoided.ID, fChoice.ID}},
		{"user_id, competition_id and resolution", ops.ForecastFilter{UserID: &ann.ID, Competition: in(comp.ID), Resolution: []*bool{&tr, nil}},
			[]int64{fYes.ID, fOpen.ID}},
		{"user_id and prop_id", ops.ForecastFilter{UserID: &bob.ID, PropID: &yes.ID}, []int64{bYes.ID}},
		{"prop_id outside the competition filter", ops.ForecastFilter{Competition: in(comp.ID), PropID: &loose.ID}, nil},
		{"competition null and user_id", ops.ForecastFilter{Competition: null, UserID: &ann.ID}, []int64{fLoose.ID}},
		{"an unknown user", ops.ForecastFilter{UserID: testdb.Ptr(missingID)}, nil},
	}
	for _, c := range filters {
		t.Run(c.name, func(t *testing.T) {
			if got := fcForecastIDs(list(t, c.filter)); !fcSameIDs(got, c.want...) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}

	t.Run("their own on an open prop is in the owner's list", func(t *testing.T) {
		got, err := svc.ListForecasts(ctx, caller(ann), ops.ForecastFilter{})
		wantOK(t, err)
		if !fcSameIDs(fcForecastIDs(got), append([]int64{fHeldBack.ID}, all...)...) {
			t.Errorf("got %v", fcForecastIDs(got))
		}
	})

	t.Run("anonymous sees the same public rows", func(t *testing.T) {
		got, err := svc.ListForecasts(ctx, opstest.Anonymous, ops.ForecastFilter{})
		wantOK(t, err)
		if !fcSameIDs(fcForecastIDs(got), all...) {
			t.Errorf("got %v", fcForecastIDs(got))
		}
	})

	t.Run("a row carries every view column, numbers as numbers and times in UTC", func(t *testing.T) {
		got := list(t, ops.ForecastFilter{UserID: &ann.ID, PropID: &yes.ID})
		if len(got) != 1 {
			t.Fatalf("got %d rows", len(got))
		}
		f := got[0]
		if f.ForecastID != fYes.ID || f.UserID != ann.ID || f.UserName != ann.Name || f.PropID != yes.ID || f.PropText != yes.Text ||
			f.PropKind != ops.KindBinary || f.PropUserID != nil || f.CategoryID == nil || *f.CategoryID != sports.ID ||
			f.CategoryName == nil || *f.CategoryName != sports.Name || f.CompetitionID == nil || *f.CompetitionID != comp.ID ||
			f.CompetitionName == nil || *f.CompetitionName != comp.Name || f.CompetitionIsPrivate == nil || *f.CompetitionIsPrivate {
			t.Errorf("row = %+v", f)
		}
		if f.Forecast == nil || *f.Forecast != 0.9 || f.Score == nil || !fcClose(*f.Score, 0.01) {
			t.Errorf("forecast %v score %v", f.Forecast, f.Score)
		}
		if f.Resolution == nil || !*f.Resolution || f.ResolutionID == nil || f.ResolutionVoided == nil || *f.ResolutionVoided {
			t.Errorf("resolution columns = %+v", f)
		}
		// The effective deadline is the competition's close date here.
		if f.CompetitionForecastsCloseDate == nil || !f.CompetitionForecastsCloseDate.Equal(*comp.ForecastsCloseDate) || f.PropForecastsDueDate != nil {
			t.Errorf("close date = %v, want the competition's %v", f.CompetitionForecastsCloseDate, comp.ForecastsCloseDate)
		}
		for name, ts := range map[string]*time.Time{
			"forecast_created_at": &f.ForecastCreatedAt, "forecast_updated_at": &f.ForecastUpdatedAt,
			"resolution_created_at": f.ResolutionCreatedAt, "resolution_updated_at": f.ResolutionUpdatedAt,
			"competition_forecasts_close_date": f.CompetitionForecastsCloseDate, "competition_forecasts_open_date": f.CompetitionForecastsOpenDate,
		} {
			if ts == nil || ts.Location() != time.UTC {
				t.Errorf("%s = %v, want a UTC time", name, ts)
			}
		}

		rows := list(t, ops.ForecastFilter{UserID: &ann.ID, Competition: in(other.ID)})
		for _, r := range rows {
			switch r.ForecastID {
			case fVoided.ID:
				// A void: settled, no answer, scored for nobody.
				if r.ResolutionID == nil || r.Resolution != nil || r.ResolutionVoided == nil || !*r.ResolutionVoided || r.Score != nil {
					t.Errorf("voided row = %+v", r)
				}
			case fChoice.ID:
				if r.Forecast != nil || r.Resolution != nil || r.ResolutionID == nil || r.Score == nil || !fcClose(*r.Score, 0.5*(0.0625+0.0625)) {
					t.Errorf("choice row = %+v", r)
				}
			}
		}
		unresolved := list(t, ops.ForecastFilter{UserID: &ann.ID, PropID: &open.ID})[0]
		if unresolved.ResolutionID != nil || unresolved.ResolutionVoided != nil || unresolved.Score != nil ||
			unresolved.ResolutionCreatedAt != nil || unresolved.ResolutionUpdatedAt != nil {
			t.Errorf("unresolved row = %+v", unresolved)
		}
	})

	t.Run("sort", func(t *testing.T) {
		// Each key, both ways, over Ann's rows: the result must be ordered by
		// that column (NULLs last ascending, first descending, as Postgres
		// orders them).
		type key struct {
			name string
			less func(a, b ops.VForecast) bool // strictly before
			null func(f ops.VForecast) bool
		}
		num := func(get func(ops.VForecast) *float64) (func(a, b ops.VForecast) bool, func(ops.VForecast) bool) {
			return func(a, b ops.VForecast) bool { return *get(a) < *get(b) }, func(f ops.VForecast) bool { return get(f) == nil }
		}
		id := func(get func(ops.VForecast) *int64) (func(a, b ops.VForecast) bool, func(ops.VForecast) bool) {
			return func(a, b ops.VForecast) bool { return *get(a) < *get(b) }, func(f ops.VForecast) bool { return get(f) == nil }
		}
		when := func(get func(ops.VForecast) *time.Time) (func(a, b ops.VForecast) bool, func(ops.VForecast) bool) {
			return func(a, b ops.VForecast) bool { return get(a).Before(*get(b)) }, func(f ops.VForecast) bool { return get(f) == nil }
		}
		mk := func(name string, less func(a, b ops.VForecast) bool, null func(ops.VForecast) bool) key {
			return key{name, less, null}
		}
		keys := []key{}
		add := func(name string, less func(a, b ops.VForecast) bool, null func(ops.VForecast) bool) {
			keys = append(keys, mk(name, less, null))
		}
		l, n := id(func(f ops.VForecast) *int64 { return &f.ForecastID })
		add("forecast_id", l, n)
		l, n = when(func(f ops.VForecast) *time.Time { return &f.ForecastCreatedAt })
		add("forecast_created_at", l, n)
		l, n = when(func(f ops.VForecast) *time.Time { return &f.ForecastUpdatedAt })
		add("forecast_updated_at", l, n)
		l, n = num(func(f ops.VForecast) *float64 { return f.Forecast })
		add("forecast", l, n)
		l, n = num(func(f ops.VForecast) *float64 { return f.Score })
		add("score", l, n)
		l, n = id(func(f ops.VForecast) *int64 { return &f.PropID })
		add("prop_id", l, n)
		l, n = id(func(f ops.VForecast) *int64 { return &f.UserID })
		add("user_id", l, n)
		add("user_name", func(a, b ops.VForecast) bool { return a.UserName < b.UserName }, func(ops.VForecast) bool { return false })
		l, n = id(func(f ops.VForecast) *int64 { return f.CompetitionID })
		add("competition_id", l, n)
		l, n = id(func(f ops.VForecast) *int64 { return f.CategoryID })
		add("category_id", l, n)
		l, n = when(func(f ops.VForecast) *time.Time { return f.ResolutionUpdatedAt })
		add("resolution_updated_at", l, n)

		for _, k := range keys {
			for _, direction := range []string{"", "asc", "desc"} {
				t.Run(k.name+" "+direction, func(t *testing.T) {
					sortBy, ok := ops.ParseForecastSort(k.name, direction)
					if !ok {
						t.Fatalf("ParseForecastSort(%q, %q) refused", k.name, direction)
					}
					got := list(t, ops.ForecastFilter{Sort: sortBy})
					if len(got) != len(all) {
						t.Fatalf("got %d rows, want %d", len(got), len(all))
					}
					desc := direction == "desc"
					for i := 1; i < len(got); i++ {
						prev, cur := got[i-1], got[i]
						pn, cn := k.null(prev), k.null(cur)
						switch {
						case pn && cn:
						case pn != cn:
							// Ascending puts NULLs last; descending first.
							if (!desc && pn) || (desc && cn) {
								t.Fatalf("NULL out of place at %d", i)
							}
						case !desc && k.less(cur, prev), desc && k.less(prev, cur):
							t.Fatalf("out of order at %d", i)
						}
					}
				})
			}
		}

		t.Run("an order is given concretely", func(t *testing.T) {
			sortBy, _ := ops.ParseForecastSort("forecast", "desc")
			got := list(t, ops.ForecastFilter{UserID: &ann.ID, Competition: in(comp.ID), Sort: sortBy})
			if len(got) != 3 || got[0].ForecastID != fYes.ID || got[1].ForecastID != fNo.ID || got[2].ForecastID != fOpen.ID {
				t.Errorf("forecast desc = %v", got)
			}
			sortBy, _ = ops.ParseForecastSort("forecast", "")
			got = list(t, ops.ForecastFilter{UserID: &ann.ID, Competition: in(comp.ID), Sort: sortBy})
			if got[0].ForecastID != fOpen.ID || got[2].ForecastID != fYes.ID {
				t.Errorf("forecast asc = %v", got)
			}
		})

		t.Run("anything off the allow-list is refused", func(t *testing.T) {
			for _, bad := range [][2]string{
				{"prop_text", ""}, {"forecast; DROP TABLE forecasts", ""}, {"Forecast", ""}, {"forecast_id ", ""},
				{"resolution", ""}, {"forecast", "ASC"}, {"forecast", "descending"}, {"forecast", "asc nulls first"},
			} {
				if _, ok := ops.ParseForecastSort(bad[0], bad[1]); ok {
					t.Errorf("ParseForecastSort(%q, %q) was accepted", bad[0], bad[1])
				}
			}
		})
		t.Run("no sort key is no order, whatever the direction says", func(t *testing.T) {
			for _, direction := range []string{"", "asc", "desc", "sideways"} {
				s, ok := ops.ParseForecastSort("", direction)
				if !ok || s != (ops.ForecastSort{}) {
					t.Errorf("ParseForecastSort(\"\", %q) = %+v, %v", direction, s, ok)
				}
			}
		})
	})
}

// The deadline: every forecast write is refused once the EFFECTIVE close
// date is reached, with "<=" at millisecond precision, for everyone.
func TestForecastDeadlineBoundaries(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	// A deadline on a whole millisecond, a week out, so "one millisecond
	// before" is unambiguous.
	deadline := time.Now().Add(7 * day).UTC().Truncate(time.Second).Add(250 * time.Millisecond)

	// set is three props that share one deadline arrangement: one to
	// create a forecast on, one with a forecast to update, one choice prop.
	type set struct {
		user          testdb.User
		create        testdb.Prop
		update        testdb.Forecast
		choice        testdb.Prop
		choiceOptions []testdb.PropOption
	}
	build := func(t *testing.T, user testdb.User, opts func() testdb.PropOpts) set {
		t.Helper()
		s := set{user: user}
		s.create = d.CreateProp(t, opts())
		s.update = d.CreateForecast(t, user.ID, d.CreateProp(t, opts()).ID, 0.5)
		s.choice, s.choiceOptions = d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, opts())
		return s
	}
	wantRefused := func(t *testing.T, s set) {
		t.Helper()
		_, err := svc.CreateForecast(ctx, caller(s.user), ops.ForecastCreate{PropID: s.create.ID, Forecast: 0.3})
		opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
		err = svc.UpdateForecast(ctx, caller(s.user), s.update.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
		_, err = svc.SaveChoiceForecast(ctx, caller(s.user), s.choice.ID, fcSave(s.choiceOptions, 0.5, 0.5))
		opstest.WantError(t, err, ops.CodeValidation, fcPastSave)
		if n := fcCountForecasts(t, d, s.create.ID) + fcCountForecasts(t, d, s.choice.ID); n != 0 {
			t.Errorf("%d rows were written", n)
		}
		if h := fcStoredHeader(t, d, s.update.ID); *h.Forecast != 0.5 {
			t.Errorf("the forecast changed to %v", *h.Forecast)
		}
	}
	wantAllowed := func(t *testing.T, s set) {
		t.Helper()
		_, err := svc.CreateForecast(ctx, caller(s.user), ops.ForecastCreate{PropID: s.create.ID, Forecast: 0.3})
		wantOK(t, err)
		wantOK(t, svc.UpdateForecast(ctx, caller(s.user), s.update.ID, fcValue(0.9), fcOnlyForecast))
		_, err = svc.SaveChoiceForecast(ctx, caller(s.user), s.choice.ID, fcSave(s.choiceOptions, 0.5, 0.5))
		wantOK(t, err)
		if h := fcStoredHeader(t, d, s.update.ID); *h.Forecast != 0.9 {
			t.Errorf("the forecast is %v, want 0.9", *h.Forecast)
		}
	}
	// boundary checks the three instants around a deadline.
	boundary := func(t *testing.T, user testdb.User, at time.Time, opts func() testdb.PropOpts) {
		t.Helper()
		t.Run("one millisecond before the deadline is allowed", func(t *testing.T) {
			s := build(t, user, opts)
			env.Clock.Set(at.Add(-time.Millisecond))
			wantAllowed(t, s)
		})
		t.Run("exactly at the deadline is refused", func(t *testing.T) {
			s := build(t, user, opts)
			env.Clock.Set(at)
			wantRefused(t, s)
		})
		t.Run("after the deadline is refused", func(t *testing.T) {
			s := build(t, user, opts)
			env.Clock.Set(at.Add(time.Millisecond))
			wantRefused(t, s)
			env.Clock.Set(at.Add(365 * day))
			wantRefused(t, s)
		})
	}

	t.Run("a private competition's prop: its own due date", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
		boundary(t, member, deadline, func() testdb.PropOpts {
			return testdb.PropOpts{CompetitionID: &comp.ID, ForecastsDueDate: &deadline}
		})
	})

	t.Run("a public competition's prop with no date of its own: the competition's close date", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		comp := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: deadline})
		boundary(t, user, deadline, func() testdb.PropOpts { return testdb.PropOpts{CompetitionID: &comp.ID} })
	})

	t.Run("the prop's own due date wins over the competition's close date", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		t.Run("when it is earlier", func(t *testing.T) {
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: deadline.Add(30 * day), EndDate: deadline.Add(60 * day)})
			boundary(t, user, deadline, func() testdb.PropOpts {
				return testdb.PropOpts{CompetitionID: &comp.ID, ForecastsDueDate: &deadline}
			})
		})
		t.Run("when it is later: the competition has closed and the prop is still open", func(t *testing.T) {
			closed := deadline.Add(-3 * day)
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: closed})
			boundary(t, user, deadline, func() testdb.PropOpts {
				return testdb.PropOpts{CompetitionID: &comp.ID, ForecastsDueDate: &deadline}
			})
		})
	})

	t.Run("a personal prop: its own due date", func(t *testing.T) {
		owner := d.CreateUser(t, testdb.UserOpts{})
		boundary(t, owner, deadline, func() testdb.PropOpts {
			return testdb.PropOpts{UserID: &owner.ID, ForecastsDueDate: &deadline}
		})
	})

	t.Run("an ownerless prop with a due date and no competition", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		boundary(t, user, deadline, func() testdb.PropOpts { return testdb.PropOpts{ForecastsDueDate: &deadline} })
	})

	t.Run("no deadline anywhere never closes", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		s := build(t, user, func() testdb.PropOpts { return testdb.PropOpts{} })
		env.Clock.Set(time.Now().Add(100 * 365 * day))
		wantAllowed(t, s)
	})

	t.Run("the comparison is at millisecond precision", func(t *testing.T) {
		// Postgres keeps microseconds; the old code compared JavaScript
		// Dates, which keep milliseconds. A deadline at ...250.456ms read as
		// ...250ms, so "now" at ...250.000ms was already too late, although
		// it is 456 microseconds before the stored instant.
		user := d.CreateUser(t, testdb.UserOpts{})
		micro := deadline.Add(456 * time.Microsecond)
		opts := func() testdb.PropOpts { return testdb.PropOpts{ForecastsDueDate: &micro} }
		t.Run("now at the same millisecond, before the stored microseconds, is refused", func(t *testing.T) {
			s := build(t, user, opts)
			if !s.create.ForecastsDueDate.Equal(micro) {
				t.Fatalf("stored deadline = %v, want %v", s.create.ForecastsDueDate, micro)
			}
			env.Clock.Set(deadline)
			wantRefused(t, s)
			env.Clock.Set(deadline.Add(100 * time.Microsecond))
			wantRefused(t, s)
		})
		t.Run("now in the millisecond before is allowed, however late in it", func(t *testing.T) {
			s := build(t, user, opts)
			env.Clock.Set(deadline.Add(-time.Microsecond))
			wantAllowed(t, s)
		})
	})

	t.Run("a site admin is refused like anyone else", func(t *testing.T) {
		siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		s := build(t, siteAdmin, func() testdb.PropOpts {
			return testdb.PropOpts{CompetitionID: &comp.ID, ForecastsDueDate: &deadline}
		})
		env.Clock.Set(deadline)
		wantRefused(t, s)
		// Nor may they change someone else's after the deadline.
		member := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, comp.ID, member.ID, testdb.RoleForecaster)
		theirs := d.CreateForecast(t, member.ID, s.create.ID, 0.5)
		err := svc.UpdateForecast(ctx, caller(siteAdmin), theirs.ID, fcValue(0.9), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcPastUpdate)
	})

	t.Run("TRAP: the opening date does not gate forecasting; a settlement does", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		t.Run("a season that has not opened yet takes forecasts", func(t *testing.T) {
			comp := d.CreateCompetition(t, testdb.CompetitionOpts{
				ForecastsOpenDate: deadline.Add(-day), ForecastsCloseDate: deadline, EndDate: deadline.Add(30 * day),
			})
			s := build(t, user, func() testdb.PropOpts { return testdb.PropOpts{CompetitionID: &comp.ID} })
			env.Clock.Set(deadline.Add(-5 * day)) // before the opening date
			wantAllowed(t, s)
		})
		// CHANGED ON PURPOSE (was "a resolved prop, and a voided one, take
		// forecasts until the deadline", which pinned all three writes
		// succeeding): a settled prop's outcome is known, so it takes no
		// forecasts. Past the deadline the deadline still answers first.
		t.Run("a resolved prop, and a voided one, take no forecasts even before the deadline", func(t *testing.T) {
			for _, settle := range []string{"resolved", "voided"} {
				s := build(t, user, func() testdb.PropOpts { return testdb.PropOpts{ForecastsDueDate: &deadline} })
				for _, propID := range []int64{s.create.ID, s.update.PropID} {
					if settle == "voided" {
						d.CreateVoidResolution(t, propID, testdb.ResolutionOpts{})
					} else {
						d.CreateResolution(t, propID, true, testdb.ResolutionOpts{})
					}
				}
				if settle == "voided" {
					d.CreateVoidResolution(t, s.choice.ID, testdb.ResolutionOpts{})
				} else {
					d.CreateChoiceResolution(t, s.choice.ID, fcOutcomes(s.choiceOptions, true, false), testdb.ResolutionOpts{})
				}
				env.Clock.Set(deadline.Add(-time.Hour))
				_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: s.create.ID, Forecast: 0.3})
				opstest.WantError(t, err, ops.CodeValidation, fcSettled)
				err = svc.UpdateForecast(ctx, caller(user), s.update.ID, fcValue(0.9), fcOnlyForecast)
				opstest.WantError(t, err, ops.CodeValidation, fcSettled)
				_, err = svc.SaveChoiceForecast(ctx, caller(user), s.choice.ID, fcSave(s.choiceOptions, 0.5, 0.5))
				opstest.WantError(t, err, ops.CodeValidation, fcSettled)
				if n := fcCountForecasts(t, d, s.create.ID) + fcCountForecasts(t, d, s.choice.ID); n != 0 {
					t.Errorf("%s: %d rows were written", settle, n)
				}
				if h := fcStoredHeader(t, d, s.update.ID); *h.Forecast != 0.5 {
					t.Errorf("%s: the forecast changed to %v", settle, *h.Forecast)
				}
				env.Clock.Set(deadline)
				wantRefused(t, s)
			}
			// The control: the same arrangement, not settled, still accepts.
			open := build(t, user, func() testdb.PropOpts { return testdb.PropOpts{ForecastsDueDate: &deadline} })
			env.Clock.Set(deadline.Add(-time.Hour))
			wantAllowed(t, open)
		})
	})
}

// A yes/no forecast must be a probability. forecasts.forecast is a bare
// numeric with no CHECK, so without this 1.5, -0.25 and NaN are stored and
// then scored. NaN and the infinities cannot arrive as JSON; they can only be
// tried by calling the operation.
func TestForecastValuesMustBeProbabilities(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := d.CreateUser(t, testdb.UserOpts{})
	bad := []struct {
		name  string
		value float64
	}{
		{"above one", 1.5},
		{"just above one", math.Nextafter(1, 2)},
		{"a percentage", 55},
		{"below zero", -0.25},
		{"just below zero", -math.SmallestNonzeroFloat64},
		{"NaN", math.NaN()},
		{"plus infinity", math.Inf(1)},
		{"minus infinity", math.Inf(-1)},
	}

	for _, c := range bad {
		t.Run("create: "+c.name, func(t *testing.T) {
			prop := d.CreateProp(t, testdb.PropOpts{})
			_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: c.value})
			opstest.WantError(t, err, ops.CodeValidation, fcOutOfRange)
			if n := fcCountForecasts(t, d, prop.ID); n != 0 {
				t.Errorf("%d rows were written", n)
			}
		})
		t.Run("update: "+c.name, func(t *testing.T) {
			forecast := d.CreateForecast(t, user.ID, d.CreateProp(t, testdb.PropOpts{}).ID, 0.5)
			err := svc.UpdateForecast(ctx, caller(user), forecast.ID, fcValue(c.value), fcOnlyForecast)
			opstest.WantError(t, err, ops.CodeValidation, fcOutOfRange)
			if h := fcStoredHeader(t, d, forecast.ID); *h.Forecast != 0.5 {
				t.Errorf("the forecast changed to %v", *h.Forecast)
			}
		})
		// Choice forecasts were already checked, by
		// rules.ValidateChoiceForecast; this pins it.
		t.Run("choice save: "+c.name, func(t *testing.T) {
			for _, kind := range []string{testdb.KindAnyOf, testdb.KindOneOf} {
				prop, options := d.CreateChoiceProp(t, kind, []string{"A", "B"}, testdb.PropOpts{})
				before := d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.5, 0.5))
				_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, c.value, 0.5))
				opstest.WantError(t, err, ops.CodeValidation, fcBetween0And1)
				if got := fcStoredOptions(t, d, before.ID); !fcSameOptions(got, options, 0.5, 0.5) {
					t.Errorf("%s: stored = %+v", kind, got)
				}
			}
		})
	}

	t.Run("0, 1 and what lies between are accepted", func(t *testing.T) {
		for _, value := range []float64{0, 1, 0.5, math.SmallestNonzeroFloat64} {
			prop := d.CreateProp(t, testdb.PropOpts{})
			id, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: prop.ID, Forecast: 0.25})
			wantOK(t, err)
			wantOK(t, svc.UpdateForecast(ctx, caller(user), id, fcValue(value), fcOnlyForecast))
			other := d.CreateProp(t, testdb.PropOpts{})
			_, err = svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: other.ID, Forecast: value})
			wantOK(t, err)
		}
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		_, err := svc.SaveChoiceForecast(ctx, caller(user), prop.ID, fcSave(options, 0, 1))
		wantOK(t, err)
	})

	t.Run("the prop's own refusals come first", func(t *testing.T) {
		closed := d.CreateProp(t, testdb.PropOpts{ForecastsDueDate: testdb.Ptr(time.Now().Add(-day))})
		_, err := svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: closed.ID, Forecast: 1.5})
		opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
		choice, _ := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		_, err = svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: choice.ID, Forecast: 1.5})
		opstest.WantError(t, err, ops.CodeValidation, fcUsePerOption)
		err = svc.UpdateForecast(ctx, caller(user), missingID, fcValue(1.5), fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeValidation, fcNotFound)
		// An unknown prop with a bad value is the value's refusal: nothing
		// about the prop was learned.
		_, err = svc.CreateForecast(ctx, caller(user), ops.ForecastCreate{PropID: missingID, Forecast: 1.5})
		opstest.WantError(t, err, ops.CodeValidation, fcOutOfRange)
	})

	t.Run("a null value on update is still the recorded quirk: the database refuses it", func(t *testing.T) {
		forecast := d.CreateForecast(t, user.ID, d.CreateProp(t, testdb.PropOpts{}).ID, 0.5)
		err := svc.UpdateForecast(ctx, caller(user), forecast.ID, ops.ForecastUpdate{Forecast: ops.Null[float64]()}, fcOnlyForecast)
		opstest.WantError(t, err, ops.CodeDatabase, fcUpdateFailed)
	})
}

// A site admin's bearer token is held to the member view everywhere: on
// every prop and forecast read, and before every prop-scoped write. The site
// admin here is NOT a member of the private competition and does NOT own the
// personal props. With the token, those do not exist: each read returns
// nothing from them and each write answers exactly as it does for an id that
// is not there, and changes no row. With a session the same person keeps
// everything row-level security gives a site admin.
func TestBearerSiteAdminIsHeldToTheMemberView(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	owner := d.CreateUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, private.ID, member.ID, testdb.RoleForecaster)
	public := fcOpenCompetition(t, d)
	due := testdb.Ptr(time.Now().Add(7 * day))
	inPrivate := func() testdb.PropOpts { return testdb.PropOpts{CompetitionID: &private.ID, ForecastsDueDate: due} }

	// Public: what the token may still see.
	pubOpen := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})
	pubResolved := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})
	pubForecast := d.CreateForecast(t, member.ID, pubOpen.ID, 0.6)
	pubResolvedForecast := d.CreateForecast(t, member.ID, pubResolved.ID, 0.6)
	d.CreateResolution(t, pubResolved.ID, true, testdb.ResolutionOpts{})

	// Hidden from the member view: the private competition's and owner's.
	privBinary := d.CreateProp(t, inPrivate())
	privEmpty := d.CreateProp(t, inPrivate())
	privResolved := d.CreateProp(t, inPrivate())
	privChoice, privOptions := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, inPrivate())
	privForecast := d.CreateForecast(t, member.ID, privBinary.ID, 0.2)
	d.CreateChoiceForecast(t, member.ID, privChoice.ID, fcSeedProbs(privOptions, 0.25, 0.75))
	d.CreateForecast(t, member.ID, privResolved.ID, 0.2)
	// Settled after the public one, so it is the most recent.
	privResolution := d.CreateResolution(t, privResolved.ID, true, testdb.ResolutionOpts{})

	persBinary := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: due})
	persEmpty := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: due})
	persResolved := d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{ForecastsDueDate: due})
	persChoice, persOptions := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{UserID: &owner.ID, ForecastsDueDate: due})
	persForecast := d.CreateForecast(t, owner.ID, persBinary.ID, 0.3)
	d.CreateForecast(t, owner.ID, persResolved.ID, 0.3)
	persResolution := d.CreateResolution(t, persResolved.ID, false, testdb.ResolutionOpts{})

	hidden := map[int64]bool{
		privBinary.ID: true, privEmpty.ID: true, privResolved.ID: true, privChoice.ID: true,
		persBinary.ID: true, persEmpty.ID: true, persResolved.ID: true, persChoice.ID: true,
	}
	bearer := opstest.BearerCaller(siteAdmin, ops.ScopeRead, ops.ScopeWrite)
	session := caller(siteAdmin)

	// reads runs every one of the four reads, in every shape that could
	// reach the hidden props, and returns the prop ids that came back.
	type result struct {
		name    string
		propIDs []int64
	}
	reads := func(t *testing.T, who *ops.Caller) []result {
		t.Helper()
		var out []result
		forecasts := func(name string, filter ops.ForecastFilter) {
			list, err := svc.ListForecasts(ctx, who, filter)
			wantOK(t, err)
			r := result{name: "ListForecasts " + name}
			for _, f := range list {
				r.propIDs = append(r.propIDs, f.PropID)
			}
			out = append(out, r)
		}
		sorted, ok := ops.ParseForecastSort("forecast_id", "desc")
		if !ok {
			t.Fatal("forecast_id is not a sort key")
		}
		forecasts("(no filter)", ops.ForecastFilter{})
		forecasts("(sorted)", ops.ForecastFilter{Sort: sorted})
		forecasts("(the private competition)", ops.ForecastFilter{Competition: testdb.Ptr(ops.ID(private.ID))})
		forecasts("(no competition)", ops.ForecastFilter{Competition: testdb.Ptr(ops.NullID)})
		forecasts("(the member)", ops.ForecastFilter{UserID: &member.ID})
		forecasts("(the owner)", ops.ForecastFilter{UserID: &owner.ID})
		forecasts("(a private prop)", ops.ForecastFilter{PropID: &privBinary.ID})
		forecasts("(a personal prop)", ops.ForecastFilter{PropID: &persBinary.ID})
		forecasts("(unresolved)", ops.ForecastFilter{Resolution: []*bool{nil}})

		for _, userID := range []int64{siteAdmin.ID, member.ID, owner.ID} {
			for _, competitionID := range []int64{private.ID, public.ID} {
				list, err := svc.ListUnforecastedProps(ctx, who, competitionID, userID)
				wantOK(t, err)
				out = append(out, result{name: fmt.Sprintf("ListUnforecastedProps(competition %d, user %d)", competitionID, userID), propIDs: prIDs(list)})
			}
			for _, competition := range []ops.NullableID{ops.ID(private.ID), ops.ID(public.ID), ops.NullID} {
				list, err := svc.ListPropsWithUserForecasts(ctx, who, userID, competition)
				wantOK(t, err)
				r := result{name: fmt.Sprintf("ListPropsWithUserForecasts(user %d, %+v)", userID, competition)}
				for _, p := range list {
					r.propIDs = append(r.propIDs, p.PropID)
				}
				out = append(out, r)
			}
			for _, limit := range []int64{1, 10} {
				list, err := svc.ListRecentlyResolvedForecasts(ctx, who, userID, limit)
				wantOK(t, err)
				r := result{name: fmt.Sprintf("ListRecentlyResolvedForecasts(user %d, limit %d)", userID, limit)}
				for _, f := range list {
					r.propIDs = append(r.propIDs, f.PropID)
				}
				out = append(out, r)
			}
		}
		return out
	}
	seen := func(results []result) (visible, leaked map[int64]bool) {
		visible, leaked = map[int64]bool{}, map[int64]bool{}
		for _, r := range results {
			for _, id := range r.propIDs {
				if hidden[id] {
					leaked[id] = true
				} else {
					visible[id] = true
				}
			}
		}
		return visible, leaked
	}

	t.Run("reads with the bearer token return nothing from what the admin is not part of", func(t *testing.T) {
		results := reads(t, bearer)
		for _, r := range results {
			for _, id := range r.propIDs {
				if hidden[id] {
					t.Errorf("%s returned hidden prop %d", r.name, id)
				}
			}
		}
		// It is a narrowing, not a blackout: the public props still come.
		visible, _ := seen(results)
		if !visible[pubOpen.ID] || !visible[pubResolved.ID] {
			t.Errorf("the public props are missing: saw %v", visible)
		}
	})

	t.Run("the member view is applied before LIMIT: a hidden forecast does not use up a place", func(t *testing.T) {
		// The member's most recently resolved forecast is in the private
		// competition. With limit 1 the token must get the public one, not
		// an empty page.
		list, err := svc.ListRecentlyResolvedForecasts(ctx, bearer, member.ID, 1)
		wantOK(t, err)
		if len(list) != 1 || list[0].ForecastID != pubResolvedForecast.ID {
			t.Errorf("limit 1 with the token = %+v, want the public forecast %d", list, pubResolvedForecast.ID)
		}
		list, err = svc.ListRecentlyResolvedForecasts(ctx, session, member.ID, 1)
		wantOK(t, err)
		if len(list) != 1 || list[0].PropID != privResolved.ID {
			t.Errorf("limit 1 with the session = %+v, want the private prop %d", list, privResolved.ID)
		}
	})

	t.Run("reads with the same admin's session are unchanged: everything", func(t *testing.T) {
		_, leaked := seen(reads(t, session))
		// privEmpty and persEmpty have no forecast but are listed by the
		// prop-based reads; every hidden prop must appear somewhere.
		for id := range hidden {
			if !leaked[id] {
				t.Errorf("the session never saw prop %d", id)
			}
		}
	})

	t.Run("a member's bearer token still reads their private competition", func(t *testing.T) {
		list, err := svc.ListForecasts(ctx, opstest.BearerCaller(member, ops.ScopeRead), ops.ForecastFilter{PropID: &privBinary.ID})
		wantOK(t, err)
		if len(list) != 1 || list[0].ForecastID != privForecast.ID {
			t.Errorf("list = %+v", list)
		}
		mine, err := svc.ListForecasts(ctx, opstest.BearerCaller(owner, ops.ScopeRead), ops.ForecastFilter{PropID: &persBinary.ID})
		wantOK(t, err)
		if len(mine) != 1 || mine[0].ForecastID != persForecast.ID {
			t.Errorf("the owner's list = %+v", mine)
		}
	})

	// snapshot is every row a write below could touch, read past row-level
	// security.
	snapshot := func(t *testing.T) string {
		t.Helper()
		var out string
		for _, q := range []string{
			`SELECT coalesce(json_agg(p ORDER BY p.id), '[]')::text FROM (SELECT id, text, notes, competition_id, user_id FROM props) p`,
			`SELECT coalesce(json_agg(o ORDER BY o.id), '[]')::text FROM (SELECT id, prop_id, text FROM prop_options) o`,
			`SELECT coalesce(json_agg(f ORDER BY f.id), '[]')::text FROM (SELECT id, prop_id, user_id, forecast FROM forecasts) f`,
			`SELECT coalesce(json_agg(fo ORDER BY fo.forecast_id, fo.option_id), '[]')::text FROM (SELECT forecast_id, option_id, probability FROM forecast_options) fo`,
			`SELECT coalesce(json_agg(r ORDER BY r.id), '[]')::text FROM (SELECT id, prop_id, resolution, voided, notes FROM resolutions) r`,
		} {
			var part string
			if err := d.Owner.QueryRow(ctx, q).Scan(&part); err != nil {
				t.Fatal(err)
			}
			out += part + "\n"
		}
		return out
	}
	// same fails unless the two errors are the same refusal (or both nil).
	same := func(t *testing.T, what string, hiddenErr, missingErr error) {
		t.Helper()
		if got, want := outcome("", hiddenErr), outcome("", missingErr); got != want {
			t.Errorf("%s: a hidden prop answers %q, a missing one %q", what, got, want)
		}
	}
	notes := func(text string) (ops.PropUpdate, []string) {
		return ops.PropUpdate{Notes: ops.Some(text)}, []string{"notes"}
	}

	t.Run("writes with the bearer token answer as for a missing prop and change no row", func(t *testing.T) {
		before := snapshot(t)
		for _, target := range []struct {
			name          string
			binary, empty testdb.Prop
			choice        testdb.Prop
			options       []testdb.PropOption
			forecast      testdb.Forecast
			resolved      testdb.Prop
			resolution    testdb.Resolution
		}{
			{"the private competition", privBinary, privEmpty, privChoice, privOptions, privForecast, privResolved, privResolution},
			{"another user's personal props", persBinary, persEmpty, persChoice, persOptions, persForecast, persResolved, persResolution},
		} {
			t.Run(target.name, func(t *testing.T) {
				// CreateForecast: an unknown prop is the generic database error.
				_, hiddenErr := svc.CreateForecast(ctx, bearer, ops.ForecastCreate{PropID: target.empty.ID, Forecast: 0.5})
				_, missingErr := svc.CreateForecast(ctx, bearer, ops.ForecastCreate{PropID: missingID, Forecast: 0.5})
				opstest.WantError(t, hiddenErr, ops.CodeDatabase, fcCreateFailed)
				same(t, "CreateForecast", hiddenErr, missingErr)

				// UpdateForecast: "Forecast not found".
				hiddenErr = svc.UpdateForecast(ctx, bearer, target.forecast.ID, fcValue(0.9), fcOnlyForecast)
				missingErr = svc.UpdateForecast(ctx, bearer, missingID, fcValue(0.9), fcOnlyForecast)
				opstest.WantError(t, hiddenErr, ops.CodeValidation, fcNotFound)
				same(t, "UpdateForecast", hiddenErr, missingErr)

				// SaveChoiceForecast: "Proposition not found".
				_, hiddenErr = svc.SaveChoiceForecast(ctx, bearer, target.choice.ID, fcSave(target.options, 0.5, 0.5))
				_, missingErr = svc.SaveChoiceForecast(ctx, bearer, missingID, fcSave(target.options, 0.5, 0.5))
				opstest.WantError(t, hiddenErr, ops.CodeNotFound, fcPropNotFound)
				same(t, "SaveChoiceForecast", hiddenErr, missingErr)

				// UpdateProp: a silent success by design...
				in, members := notes("written through a bearer token")
				hiddenErr = svc.UpdateProp(ctx, bearer, target.binary.ID, in, members)
				missingErr = svc.UpdateProp(ctx, bearer, missingID, in, members)
				wantOK(t, hiddenErr)
				same(t, "UpdateProp", hiddenErr, missingErr)
				// ...except where an unknown id fails too: the empty SET,
				hiddenErr = svc.UpdateProp(ctx, bearer, target.binary.ID, ops.PropUpdate{}, nil)
				missingErr = svc.UpdateProp(ctx, bearer, missingID, ops.PropUpdate{}, nil)
				opstest.WantError(t, hiddenErr, ops.CodeDatabase, "Failed to update proposition")
				same(t, "UpdateProp with nothing to set", hiddenErr, missingErr)
				// and a value the database cannot take, whatever the row.
				tooBig := ops.PropUpdate{CategoryID: ops.Some(int64(math.MaxInt32) + 1)}
				hiddenErr = svc.UpdateProp(ctx, bearer, target.binary.ID, tooBig, []string{"category_id"})
				missingErr = svc.UpdateProp(ctx, bearer, missingID, tooBig, []string{"category_id"})
				same(t, "UpdateProp with a value outside int4", hiddenErr, missingErr)

				// DeleteProp: a silent success by design.
				hiddenErr = svc.DeleteProp(ctx, bearer, target.empty.ID)
				missingErr = svc.DeleteProp(ctx, bearer, missingID)
				wantOK(t, hiddenErr)
				same(t, "DeleteProp", hiddenErr, missingErr)

				// UpdatePropOptions: "not found or has no options".
				hiddenErr = svc.UpdatePropOptions(ctx, bearer, target.choice.ID, prLabels(target.options, "X", "Y"))
				missingErr = svc.UpdatePropOptions(ctx, bearer, missingID, prLabels(target.options, "X", "Y"))
				opstest.WantError(t, hiddenErr, ops.CodeNotFound, prOptionsNoneFound)
				same(t, "UpdatePropOptions", hiddenErr, missingErr)

				// ResolveProp, UnresolveProp: "Proposition not found".
				hiddenErr = svc.ResolveProp(ctx, bearer, target.binary.ID, rsYes())
				missingErr = svc.ResolveProp(ctx, bearer, missingID, rsYes())
				opstest.WantError(t, hiddenErr, ops.CodeNotFound, fcPropNotFound)
				same(t, "ResolveProp", hiddenErr, missingErr)
				hiddenErr = svc.UnresolveProp(ctx, bearer, target.resolved.ID)
				missingErr = svc.UnresolveProp(ctx, bearer, missingID)
				opstest.WantError(t, hiddenErr, ops.CodeNotFound, fcPropNotFound)
				same(t, "UnresolveProp", hiddenErr, missingErr)

				// DeleteResolution: "Resolution not found".
				hiddenErr = svc.DeleteResolution(ctx, bearer, target.resolution.ID)
				missingErr = svc.DeleteResolution(ctx, bearer, missingID)
				opstest.WantError(t, hiddenErr, ops.CodeNotFound, "Resolution not found")
				same(t, "DeleteResolution", hiddenErr, missingErr)
			})
		}
		if after := snapshot(t); after != before {
			t.Errorf("a refused bearer write changed the database:\nbefore %s\nafter  %s", before, after)
		}
	})

	t.Run("the bearer token still writes what the admin is part of", func(t *testing.T) {
		in, members := notes("a public prop, by token")
		wantOK(t, svc.UpdateProp(ctx, bearer, pubOpen.ID, in, members))
		if row := prPropByID(t, d, pubOpen.ID); row.Notes == nil || *row.Notes != "a public prop, by token" {
			t.Errorf("notes = %v", row.Notes)
		}
		wantOK(t, svc.UpdateForecast(ctx, bearer, pubForecast.ID, fcValue(0.9), fcOnlyForecast))
		if h := fcStoredHeader(t, d, pubForecast.ID); *h.Forecast != 0.9 {
			t.Errorf("the public forecast is %v", *h.Forecast)
		}
		wantOK(t, svc.UnresolveProp(ctx, bearer, pubResolved.ID))
		_, err := svc.CreateForecast(ctx, bearer, ops.ForecastCreate{PropID: pubResolved.ID, Forecast: 0.5})
		wantOK(t, err)
	})

	t.Run("writes with the same admin's session are unchanged: they go through", func(t *testing.T) {
		for _, target := range []struct {
			binary, empty testdb.Prop
			choice        testdb.Prop
			options       []testdb.PropOption
			forecast      testdb.Forecast
			resolved      testdb.Prop
			resolution    testdb.Resolution
		}{
			{privBinary, privEmpty, privChoice, privOptions, privForecast, privResolved, privResolution},
			{persBinary, persEmpty, persChoice, persOptions, persForecast, persResolved, persResolution},
		} {
			id, err := svc.CreateForecast(ctx, session, ops.ForecastCreate{PropID: target.empty.ID, Forecast: 0.5})
			wantOK(t, err)
			if h := fcStoredHeader(t, d, id); h == nil || h.UserID != siteAdmin.ID {
				t.Errorf("stored %+v", h)
			}
			wantOK(t, svc.UpdateForecast(ctx, session, target.forecast.ID, fcValue(0.9), fcOnlyForecast))
			if h := fcStoredHeader(t, d, target.forecast.ID); *h.Forecast != 0.9 {
				t.Errorf("a site admin's session did not update the forecast: %v", *h.Forecast)
			}
			_, err = svc.SaveChoiceForecast(ctx, session, target.choice.ID, fcSave(target.options, 0.5, 0.5))
			wantOK(t, err)
			in, members := notes("by session")
			wantOK(t, svc.UpdateProp(ctx, session, target.binary.ID, in, members))
			if row := prPropByID(t, d, target.binary.ID); row.Notes == nil || *row.Notes != "by session" {
				t.Errorf("notes = %v", row.Notes)
			}
			wantOK(t, svc.UpdatePropOptions(ctx, session, target.choice.ID, prLabels(target.options, "X", "Y")))
			if got := prOptionTexts(prStoredOptions(t, d, target.choice.ID)); len(got) != 2 || got[0] != "X" || got[1] != "Y" {
				t.Errorf("options = %v", got)
			}
			wantOK(t, svc.DeleteResolution(ctx, session, target.resolution.ID))
			if rsHeader(t, d, target.resolved.ID) != nil {
				t.Error("the resolution is still there")
			}
			wantOK(t, svc.ResolveProp(ctx, session, target.resolved.ID, rsYes()))
			wantOK(t, svc.UnresolveProp(ctx, session, target.resolved.ID))
			if rsHeader(t, d, target.resolved.ID) != nil {
				t.Error("the resolution is still there after unresolve")
			}
			// privResolved / persResolved carry a forecast, which blocks a
			// delete; a fresh prop of the same sort shows the delete works.
			gone := d.CreateProp(t, testdb.PropOpts{CompetitionID: target.binary.CompetitionID, UserID: target.binary.UserID, ForecastsDueDate: due})
			wantOK(t, svc.DeleteProp(ctx, session, gone.ID))
			if prPropByID(t, d, gone.ID) != nil {
				t.Error("a site admin's session did not delete the prop")
			}
		}
	})
}
