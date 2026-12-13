package ops_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The caller matrix of operations.md section 4.3, the forecast rows: every
// forecast operation against the five kinds of caller of matrix_test.go
// (A anonymous, S signed in and in nothing, M forecaster in the private
// competition, CA its admin, SA a site admin who is not a member).
//
// Where the cells differ from the inventory's table:
//
//   - createForecast and updateForecast answer an anonymous caller with the
//     old proxy's 401 text (old: a database error, and "Forecast not found").
//   - The row "createForecast, user_id != self" is gone: the forecast is
//     always the caller's, so a site admin can no longer write one in
//     another user's name.
//   - The inventory marks some cells "n/a" or "—" (a member forecasting a
//     public prop; a member whose "not visible" forecast is in fact visible).
//     They are filled in here with what really happens.

const (
	fcU   = "UNAUTHORIZED: " + fcSignedOut
	fcU16 = "UNAUTHORIZED: " + fcLoggedInToSay
	fcDB  = "DATABASE_ERROR: " + fcCreateFailed
	fcVE  = "VALIDATION_ERROR: " + fcNotFound
	fcNF  = "NOT_FOUND: " + fcPropNotFound
)

type fcFixture struct {
	*matrixFixture
	// open is a public competition still taking forecasts.
	open testdb.Competition
	// One yes/no prop of each sort, none forecast by the caller.
	publicProp, looseProp, privateProp, othersPersonal testdb.Prop
	// other's forecasts: on the public prop, the private one and their own
	// personal one.
	onPublic, onPrivate, onPersonal testdb.Forecast
	publicChoice, privateChoice     testdb.Prop
	publicOptions, privateOptions   []testdb.PropOption
}

// fcNewFixture is the fixture with other's three forecast props settled, as
// the reads of resolved forecasts and the score tests want it.
func fcNewFixture(t *testing.T, env *opstest.Env, kind string) *fcFixture {
	t.Helper()
	f := fcNewOpenFixture(t, env, kind)
	f.settle(t)
	return f
}

// fcNewOpenFixture is the fixture with nothing settled: a settled prop takes
// no forecast writes, so the write rows of the matrix need the props open.
func fcNewOpenFixture(t *testing.T, env *opstest.Env, kind string) *fcFixture {
	t.Helper()
	f := &fcFixture{matrixFixture: newMatrixFixture(t, env, kind)}
	d := f.d
	f.open = d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(7 * day)})
	f.publicProp = d.CreateCompetitionProp(t, f.open.ID, testdb.PropOpts{})
	f.looseProp = d.CreateProp(t, testdb.PropOpts{})
	f.privateProp = d.CreateCompetitionProp(t, f.private.ID, testdb.PropOpts{})
	f.othersPersonal = d.CreatePersonalProp(t, f.other.ID, testdb.PropOpts{})
	f.onPublic = d.CreateForecast(t, f.other.ID, f.publicProp.ID, 0.25)
	f.onPrivate = d.CreateForecast(t, f.other.ID, f.privateProp.ID, 0.25)
	f.onPersonal = d.CreateForecast(t, f.other.ID, f.othersPersonal.ID, 0.25)
	f.publicChoice, f.publicOptions = d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &f.open.ID})
	f.privateChoice, f.privateOptions = d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &f.private.ID})
	return f
}

// settle resolves the three props other has forecast.
func (f *fcFixture) settle(t *testing.T) {
	t.Helper()
	for _, p := range []testdb.Prop{f.publicProp, f.privateProp, f.othersPersonal} {
		f.d.CreateResolution(t, p.ID, true, testdb.ResolutionOpts{})
	}
}

// fcWhere says which of other's three forecasts a result holds.
func fcWhere(f *fcFixture, propIDs []int64) string {
	has := func(id int64) int {
		for _, p := range propIDs {
			if p == id {
				return 1
			}
		}
		return 0
	}
	return fmt.Sprintf("ok:public=%d private=%d personal=%d", has(f.publicProp.ID), has(f.privateProp.ID), has(f.othersPersonal.ID))
}

// fcUpdateCell updates a forecast that is not the caller's and reports
// whether anything changed.
func fcUpdateCell(t *testing.T, f *fcFixture, forecast testdb.Forecast) string {
	t.Helper()
	err := f.svc.UpdateForecast(ctx, f.caller, forecast.ID, fcValue(0.75), fcOnlyForecast)
	if err != nil {
		return outcome("", err)
	}
	if h := fcStoredHeader(t, f.d, forecast.ID); *h.Forecast == 0.75 {
		return "ok:updated"
	}
	return "noop"
}

func TestCallerMatrixForecasts(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "S", "M", "CA", "SA"}

	publicOnly := "ok:public=1 private=0 personal=0"
	withPrivate := "ok:public=1 private=1 personal=0"
	everything := "ok:public=1 private=1 personal=1"
	// Readable by: everyone the public rows; members the private
	// competition's; a site admin everything. That is once the props are
	// settled (or closed): until then a site admin alone reads another
	// user's forecasts (TestForecastsAreHeldBackUntilForecastingCloses).
	reads := [5]string{publicOnly, publicOnly, withPrivate, withPrivate, everything}
	nothing := "ok:public=0 private=0 personal=0"
	heldBack := [5]string{nothing, nothing, nothing, nothing, everything}

	listOthers := func(t *testing.T, f *fcFixture) string {
		list, err := f.svc.ListForecasts(ctx, f.caller, ops.ForecastFilter{UserID: &f.other.ID})
		if err != nil {
			return outcome("", err)
		}
		ids := make([]int64, len(list))
		for i, r := range list {
			ids[i] = r.PropID
		}
		return fcWhere(f, ids)
	}
	columnOfOthers := func(t *testing.T, f *fcFixture) string {
		var ids []int64
		for _, competition := range []ops.NullableID{ops.ID(f.open.ID), ops.ID(f.private.ID), ops.NullID} {
			list, err := f.svc.ListPropsWithUserForecasts(ctx, f.caller, f.other.ID, competition)
			if err != nil {
				return outcome("", err)
			}
			for _, p := range list {
				if p.UserForecast != nil && *p.UserForecast == 0.25 {
					ids = append(ids, p.PropID)
				}
			}
		}
		return fcWhere(f, ids)
	}

	createOn := func(prop func(f *fcFixture) testdb.Prop) func(t *testing.T, f *fcFixture) string {
		return func(t *testing.T, f *fcFixture) string {
			p := prop(f)
			id, err := f.svc.CreateForecast(ctx, f.caller, ops.ForecastCreate{PropID: p.ID, Forecast: 0.5})
			if err != nil {
				return outcome("", err)
			}
			if h := fcStoredHeader(t, f.d, id); h == nil || h.UserID != f.self.ID || h.PropID != p.ID {
				return fmt.Sprintf("ok, but stored %+v", h)
			}
			return "ok"
		}
	}
	saveOn := func(prop func(f *fcFixture) (testdb.Prop, []testdb.PropOption)) func(t *testing.T, f *fcFixture) string {
		return func(t *testing.T, f *fcFixture) string {
			p, options := prop(f)
			id, err := f.svc.SaveChoiceForecast(ctx, f.caller, p.ID, fcSave(options, 0.5, 0.5))
			if err != nil {
				return outcome("", err)
			}
			if h := fcStoredHeader(t, f.d, id); h == nil || h.UserID != f.self.ID || len(fcStoredOptions(t, f.d, id)) != 2 {
				return fmt.Sprintf("ok, but stored %+v", h)
			}
			return "ok"
		}
	}

	rows := []struct {
		operation string
		run       func(t *testing.T, f *fcFixture) string
		want      [5]string
	}{
		{
			"getForecasts (another user's id, settled props)",
			func(t *testing.T, f *fcFixture) string {
				f.settle(t)
				return listOthers(t, f)
			},
			reads,
		},
		{
			"getForecasts (another user's id, open props)",
			listOthers,
			heldBack,
		},
		{
			"getRecentlyResolvedForecasts (another user's id)",
			func(t *testing.T, f *fcFixture) string {
				f.settle(t)
				list, err := f.svc.ListRecentlyResolvedForecasts(ctx, f.caller, f.other.ID, 10)
				if err != nil {
					return outcome("", err)
				}
				ids := make([]int64, len(list))
				for i, r := range list {
					ids[i] = r.PropID
				}
				return fcWhere(f, ids)
			},
			reads,
		},
		{
			"getPropsWithUserForecasts (another user's id, settled props; public, private, personal)",
			func(t *testing.T, f *fcFixture) string {
				f.settle(t)
				return columnOfOthers(t, f)
			},
			reads,
		},
		{
			"getPropsWithUserForecasts (another user's id, open props; public, private, personal)",
			columnOfOthers,
			heldBack,
		},
		{
			"getUnforecastedProps (another user's id; public, private)",
			func(t *testing.T, f *fcFixture) string {
				// target has forecast nothing, so every visible prop is owed.
				counts := make([]int, 2)
				for i, competitionID := range []int64{f.open.ID, f.private.ID} {
					list, err := f.svc.ListUnforecastedProps(ctx, f.caller, competitionID, f.target.ID)
					if err != nil {
						return outcome("", err)
					}
					counts[i] = len(list)
				}
				return fmt.Sprintf("ok:public=%d private=%d", counts[0], counts[1])
			},
			[5]string{"ok:public=2 private=0", "ok:public=2 private=0", "ok:public=2 private=2", "ok:public=2 private=2", "ok:public=2 private=2"},
		},
		{
			"createForecast (public-competition prop)",
			createOn(func(f *fcFixture) testdb.Prop { return f.publicProp }),
			[5]string{fcU, "ok", "ok", "ok", "ok"},
		},
		{
			"createForecast (ownerless prop)",
			createOn(func(f *fcFixture) testdb.Prop { return f.looseProp }),
			[5]string{fcU, "ok", "ok", "ok", "ok"},
		},
		{
			"createForecast (private-competition prop)",
			createOn(func(f *fcFixture) testdb.Prop { return f.privateProp }),
			[5]string{fcU, fcDB, "ok", "ok", "ok"},
		},
		{
			"createForecast (own personal prop)",
			func(t *testing.T, f *fcFixture) string {
				if f.caller == nil {
					return na // nobody to own it
				}
				mine := f.d.CreatePersonalProp(t, f.self.ID, testdb.PropOpts{})
				return createOn(func(*fcFixture) testdb.Prop { return mine })(t, f)
			},
			[5]string{na, "ok", "ok", "ok", "ok"},
		},
		{
			"createForecast (someone else's personal prop)",
			createOn(func(f *fcFixture) testdb.Prop { return f.othersPersonal }),
			// A site admin's insert passes the admin policy on forecasts.
			[5]string{fcU, fcDB, fcDB, fcDB, "ok"},
		},
		{
			"updateForecast (own)",
			func(t *testing.T, f *fcFixture) string {
				if f.caller == nil {
					return na
				}
				mine := f.d.CreateForecast(t, f.self.ID, f.looseProp.ID, 0.1)
				err := f.svc.UpdateForecast(ctx, f.caller, mine.ID, fcValue(0.75), fcOnlyForecast)
				if err != nil {
					return outcome("", err)
				}
				if h := fcStoredHeader(t, f.d, mine.ID); *h.Forecast != 0.75 {
					return "noop"
				}
				return "ok:updated"
			},
			[5]string{na, "ok:updated", "ok:updated", "ok:updated", "ok:updated"},
		},
		{
			"updateForecast (someone else's, on a public prop)",
			// Held back while the prop is open, so "Forecast not found" like
			// any other a caller cannot see (it was a silent no-op).
			func(t *testing.T, f *fcFixture) string { return fcUpdateCell(t, f, f.onPublic) },
			[5]string{fcU, fcVE, fcVE, fcVE, "ok:updated"},
		},
		{
			"updateForecast (someone else's, on a private-competition prop)",
			func(t *testing.T, f *fcFixture) string { return fcUpdateCell(t, f, f.onPrivate) },
			[5]string{fcU, fcVE, fcVE, fcVE, "ok:updated"},
		},
		{
			"updateForecast (someone else's, on their personal prop)",
			func(t *testing.T, f *fcFixture) string { return fcUpdateCell(t, f, f.onPersonal) },
			[5]string{fcU, fcVE, fcVE, fcVE, "ok:updated"},
		},
		{
			"updateForecast (a body that is not exactly {forecast})",
			func(t *testing.T, f *fcFixture) string {
				return outcome("", f.svc.UpdateForecast(ctx, f.caller, f.onPublic.ID, fcValue(0.75), []string{}))
			},
			[5]string{fcU, "UNAUTHORIZED: Unauthorized", "UNAUTHORIZED: Unauthorized", "UNAUTHORIZED: Unauthorized", "UNAUTHORIZED: Unauthorized"},
		},
		{
			"saveChoiceForecast (public-competition prop)",
			saveOn(func(f *fcFixture) (testdb.Prop, []testdb.PropOption) { return f.publicChoice, f.publicOptions }),
			[5]string{fcU16, "ok", "ok", "ok", "ok"},
		},
		{
			"saveChoiceForecast (private-competition prop)",
			saveOn(func(f *fcFixture) (testdb.Prop, []testdb.PropOption) { return f.privateChoice, f.privateOptions }),
			[5]string{fcU16, fcNF, "ok", "ok", "ok"},
		},
	}

	for _, row := range rows {
		t.Run(row.operation, func(t *testing.T) {
			for i, kind := range kinds {
				t.Run(kind, func(t *testing.T) {
					// Unsettled (the fixture used to settle the three props
					// for every row): the create and update rows are about
					// who may write, and a settled prop refuses everyone.
					f := fcNewOpenFixture(t, env, kind)
					if got := row.run(t, f); got != row.want[i] {
						t.Errorf("got  %s\nwant %s", got, row.want[i])
					}
				})
			}
		})
	}

	// "All forecast writes additionally fail with VE past the effective
	// deadline, for every caller kind including site admins."
	t.Run("past the deadline every signed-in caller is refused", func(t *testing.T) {
		for _, kind := range kinds[1:] {
			t.Run(kind, func(t *testing.T) {
				f := fcNewFixture(t, env, kind)
				past := testdb.Ptr(time.Now().Add(-time.Minute))
				closed := f.d.CreateProp(t, testdb.PropOpts{ForecastsDueDate: past})
				mine := f.d.CreateForecast(t, f.self.ID, f.d.CreateProp(t, testdb.PropOpts{ForecastsDueDate: past}).ID, 0.5)
				choice, options := f.d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{ForecastsDueDate: past})
				_, err := f.svc.CreateForecast(ctx, f.caller, ops.ForecastCreate{PropID: closed.ID, Forecast: 0.5})
				opstest.WantError(t, err, ops.CodeValidation, fcPastCreate)
				opstest.WantError(t, f.svc.UpdateForecast(ctx, f.caller, mine.ID, fcValue(0.9), fcOnlyForecast), ops.CodeValidation, fcPastUpdate)
				_, err = f.svc.SaveChoiceForecast(ctx, f.caller, choice.ID, fcSave(options, 0.5, 0.5))
				opstest.WantError(t, err, ops.CodeValidation, fcPastSave)
			})
		}
	})
}
