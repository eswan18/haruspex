package api_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// vForecastMembers is API.md section 3.5 VForecast, all twenty-nine members.
var vForecastMembers = []string{"forecast_id", "forecast", "forecast_created_at", "forecast_updated_at", "user_id", "user_name",
	"prop_id", "prop_text", "prop_notes", "prop_kind", "prop_user_id", "prop_forecasts_due_date", "prop_resolution_due_date",
	"prop_created_by_user_id", "category_id", "category_name", "competition_id", "competition_name", "competition_is_private",
	"competition_forecasts_close_date", "competition_forecasts_open_date", "resolution_id", "resolution", "resolution_user_id",
	"resolution_notes", "resolution_created_at", "resolution_updated_at", "resolution_voided", "score"}

type forecastRow struct {
	UserID   int64
	PropID   int64
	Forecast *float64
}

func (h *harness) forecastRow(t *testing.T, forecastID int64) *forecastRow {
	t.Helper()
	var f forecastRow
	if err := h.DB.Owner.QueryRow(ctx, `SELECT user_id, prop_id, forecast::float8 FROM forecasts WHERE id = $1`, forecastID).
		Scan(&f.UserID, &f.PropID, &f.Forecast); err != nil {
		return nil
	}
	return &f
}

func (h *harness) probabilities(t *testing.T, forecastID int64) map[int64]float64 {
	t.Helper()
	rows, err := h.DB.Owner.Query(ctx, `SELECT option_id, probability FROM forecast_options WHERE forecast_id = $1`, forecastID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]float64{}
	for rows.Next() {
		var option int64
		var p float64
		if err := rows.Scan(&option, &p); err != nil {
			t.Fatal(err)
		}
		out[option] = p
	}
	return out
}

func forecastIDs(list []map[string]any) []int64 {
	out := make([]int64, 0, len(list))
	for _, o := range list {
		out = append(out, int64(o["forecast_id"].(float64)))
	}
	return out
}

func sameIDs(got []int64, want ...int64) bool {
	seen := map[int64]int{}
	for _, g := range got {
		seen[g]++
	}
	for _, w := range want {
		seen[w]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestE20ListForecasts(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	yes := w.privateProp(t, h)
	open := w.privateProp(t, h)
	choice, o := w.privateChoice(t, h, testdb.KindOneOf)
	personal := d.CreatePersonalProp(t, w.forecaster.ID, testdb.PropOpts{ForecastsDueDate: &w.future})

	fYes := d.CreateForecast(t, w.forecaster.ID, yes.ID, 0.7)
	fYesAdmin := d.CreateForecast(t, w.admin.ID, yes.ID, 0.2)
	fOpen := d.CreateForecast(t, w.forecaster.ID, open.ID, 0.4)
	fChoice := d.CreateChoiceForecast(t, w.forecaster.ID, choice.ID, []testdb.OptionProbability{
		{OptionID: o[0].ID, Probability: 0.5}, {OptionID: o[1].ID, Probability: 0.5}, {OptionID: o[2].ID, Probability: 0}})
	fPersonal := d.CreateForecast(t, w.forecaster.ID, personal.ID, 0.9)
	d.CreateResolution(t, yes.ID, true, testdb.ResolutionOpts{UserID: &w.admin.ID})
	d.CreateChoiceResolution(t, choice.ID, []testdb.OptionOutcome{
		{OptionID: o[0].ID, Outcome: true}, {OptionID: o[1].ID, Outcome: false}, {OptionID: o[2].ID, Outcome: false}}, testdb.ResolutionOpts{})
	me := session(w.forecaster)
	// all is every forecast the caller can see that matches query ("" or
	// "&name=value"). E20 wants one of its three filters, so it is read in
	// two halves: every prop here is in the private competition or in none.
	all := func(t *testing.T, caller *ops.Caller, query string) []map[string]any {
		t.Helper()
		return append(
			array(t, h.do(caller, "GET", "/forecasts?competition_id="+id(w.private.ID)+query, "")),
			array(t, h.do(caller, "GET", "/forecasts?competition_id=null"+query, ""))...)
	}

	t.Run("200 VForecast[], every member present, numbers as numbers, times in UTC", func(t *testing.T) {
		list := all(t, me, "")
		if !sameIDs(forecastIDs(list), fYes.ID, fYesAdmin.ID, fOpen.ID, fChoice.ID, fPersonal.ID) {
			t.Fatalf("ids = %v", forecastIDs(list))
		}
		for _, f := range list {
			wantMembers(t, f, vForecastMembers...)
			wantUTC(t, f, "forecast_created_at")
			wantUTC(t, f, "forecast_updated_at")
		}
		resolved := find(list, "forecast_id", fYes.ID)
		if wantNumber(t, resolved, "forecast") != 0.7 {
			t.Errorf("forecast = %v", resolved["forecast"])
		}
		if score := wantNumber(t, resolved, "score"); score < 0.0899 || score > 0.0901 {
			t.Errorf("score = %v, want 0.09", score)
		}
		wantUTC(t, resolved, "resolution_created_at")
		wantUTC(t, resolved, "resolution_updated_at")
		if resolved["resolution"] != true || resolved["resolution_voided"] != false || resolved["user_name"] != w.forecaster.Name {
			t.Errorf("resolved = %v", resolved)
		}
		unresolved := find(list, "forecast_id", fOpen.ID)
		for _, name := range []string{"score", "resolution_id", "resolution", "resolution_created_at", "resolution_updated_at", "resolution_voided"} {
			if unresolved[name] != nil {
				t.Errorf("unresolved %s = %v, want null", name, unresolved[name])
			}
		}
		c := find(list, "forecast_id", fChoice.ID)
		if c["forecast"] != nil || c["resolution"] != nil || c["resolution_id"] == nil {
			t.Errorf("choice = %v", c)
		}
		if score := wantNumber(t, c, "score"); score != 0.25 {
			t.Errorf("choice score = %v, want 0.25", score)
		}
	})
	t.Run("an empty result is [] and a non-member sees nothing of the private competition", func(t *testing.T) {
		for _, competition := range []string{id(w.private.ID), "null"} {
			rec := h.do(session(w.outsider), "GET", "/forecasts?competition_id="+competition, "")
			if rec.Code != 200 || rec.Body.String() != "[]\n" {
				t.Errorf("competition_id=%s: got %d %q", competition, rec.Code, rec.Body.String())
			}
		}
		if rec := h.do(nil, "GET", "/forecasts?prop_id="+id(yes.ID), ""); rec.Body.String() != "[]\n" {
			t.Errorf("anonymous got %q", rec.Body.String())
		}
	})
	t.Run("user_id, prop_id and competition_id filter, ANDed", func(t *testing.T) {
		got := forecastIDs(array(t, h.do(me, "GET", "/forecasts?user_id="+id(w.admin.ID), "")))
		if !sameIDs(got, fYesAdmin.ID) {
			t.Errorf("user_id: %v", got)
		}
		got = forecastIDs(array(t, h.do(me, "GET", "/forecasts?prop_id="+id(yes.ID), "")))
		if !sameIDs(got, fYes.ID, fYesAdmin.ID) {
			t.Errorf("prop_id: %v", got)
		}
		got = forecastIDs(array(t, h.do(me, "GET", "/forecasts?competition_id=null", "")))
		if !sameIDs(got, fPersonal.ID) {
			t.Errorf("competition_id=null: %v", got)
		}
		got = forecastIDs(array(t, h.do(me, "GET", "/forecasts?competition_id="+id(w.private.ID)+"&user_id="+id(w.forecaster.ID)+"&prop_id="+id(open.ID), "")))
		if !sameIDs(got, fOpen.ID) {
			t.Errorf("all three: %v", got)
		}
	})
	t.Run("resolution is repeatable; null also matches resolved choice props", func(t *testing.T) {
		got := forecastIDs(all(t, me, "&resolution=true"))
		if !sameIDs(got, fYes.ID, fYesAdmin.ID) {
			t.Errorf("true: %v", got)
		}
		got = forecastIDs(all(t, me, "&resolution=false"))
		if len(got) != 0 {
			t.Errorf("false: %v", got)
		}
		got = forecastIDs(all(t, me, "&resolution=null"))
		if !sameIDs(got, fOpen.ID, fChoice.ID, fPersonal.ID) {
			t.Errorf("null: %v", got)
		}
		got = forecastIDs(array(t, h.do(me, "GET", "/forecasts?resolution=true&resolution=null&user_id="+id(w.forecaster.ID), "")))
		if !sameIDs(got, fYes.ID, fOpen.ID, fChoice.ID, fPersonal.ID) {
			t.Errorf("true+null: %v", got)
		}
	})
	t.Run("sort and order", func(t *testing.T) {
		mine := "/forecasts?user_id=" + id(w.forecaster.ID) + "&resolution=true&resolution=null"
		asc := forecastIDs(array(t, h.do(me, "GET", mine+"&sort=forecast_id", "")))
		if !reflect.DeepEqual(asc, []int64{fYes.ID, fOpen.ID, fChoice.ID, fPersonal.ID}) {
			t.Errorf("asc = %v", asc)
		}
		explicit := forecastIDs(array(t, h.do(me, "GET", mine+"&sort=forecast_id&order=asc", "")))
		if !reflect.DeepEqual(explicit, asc) {
			t.Errorf("order=asc = %v", explicit)
		}
		desc := forecastIDs(array(t, h.do(me, "GET", mine+"&sort=forecast_id&order=desc", "")))
		if !reflect.DeepEqual(desc, []int64{fPersonal.ID, fChoice.ID, fOpen.ID, fYes.ID}) {
			t.Errorf("desc = %v", desc)
		}
		byProp := forecastIDs(array(t, h.do(me, "GET", "/forecasts?prop_id="+id(yes.ID)+"&sort=user_name&order=desc", "")))
		want := []int64{fYes.ID, fYesAdmin.ID}
		if w.admin.Name > w.forecaster.Name {
			want = []int64{fYesAdmin.ID, fYes.ID}
		}
		if !reflect.DeepEqual(byProp, want) {
			t.Errorf("by user_name desc = %v, want %v", byProp, want)
		}
		for _, key := range []string{"forecast_created_at", "forecast_updated_at", "forecast", "score", "prop_id", "user_id",
			"competition_id", "category_id", "resolution_updated_at"} {
			array(t, h.do(me, "GET", mine+"&sort="+key, ""))
		}
	})
	t.Run("400 Unknown sort key for a key or an order outside the list", func(t *testing.T) {
		for _, q := range []string{"sort=prop_text", "sort=forecast_id%3Bdrop", "sort=FORECAST_ID", "sort=forecast_id&order=sideways",
			"sort=forecast_id&order=DESC"} {
			wantError(t, h.do(me, "GET", "/forecasts?"+q, ""), 400, "VALIDATION_ERROR", "Unknown sort key")
		}
	})
	t.Run("order without sort is ignored, whatever it says", func(t *testing.T) {
		array(t, h.do(me, "GET", "/forecasts?prop_id="+id(yes.ID)+"&order=desc", ""))
		array(t, h.do(me, "GET", "/forecasts?prop_id="+id(yes.ID)+"&order=sideways", ""))
	})
	t.Run("400 Invalid request parameters for values of the wrong type", func(t *testing.T) {
		for _, q := range []string{"user_id=abc", "user_id=null", "user_id=", "prop_id=1.5", "competition_id=none",
			"resolution=maybe", "resolution=true&resolution=1", "user_id=1&user_id=2"} {
			wantError(t, h.do(me, "GET", "/forecasts?"+q, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
	t.Run("400 Invalid request parameters without user_id, competition_id or prop_id, for every caller", func(t *testing.T) {
		for _, q := range []string{"", "?resolution=true", "?sort=forecast_id&order=desc", "?order=desc", "?competition=1"} {
			for _, caller := range []*ops.Caller{me, session(w.admin), nil, opstest.BearerCaller(w.admin, ops.ScopeRead)} {
				wantError(t, h.do(caller, "GET", "/forecasts"+q, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
			}
		}
	})
}

func TestE21CreateForecast(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	prop := w.privateProp(t, h)
	body := func(propID int64, rest string) string { return fmt.Sprintf(`{"prop_id":%d%s}`, propID, rest) }

	t.Run("401 anonymous, with the signed-out text", func(t *testing.T) {
		wantError(t, h.do(nil, "POST", "/forecasts", body(prop.ID, `,"forecast":0.3`)), 401, "UNAUTHORIZED",
			"You've been signed out. Sign in again to send this.")
	})
	t.Run("200 IdResponse; the forecast is the caller's whatever user_id the body carries", func(t *testing.T) {
		out := object(t, h.do(session(w.forecaster), "POST", "/forecasts", body(prop.ID, `,"forecast":0.3,"user_id":`+id(w.admin.ID))))
		wantMembers(t, out, "id")
		row := h.forecastRow(t, int64(wantNumber(t, out, "id")))
		if row == nil || row.UserID != w.forecaster.ID || row.PropID != prop.ID || row.Forecast == nil || *row.Forecast != 0.3 {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("500 for a second forecast on the same prop, and for a prop the caller may not forecast", func(t *testing.T) {
		wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", body(prop.ID, `,"forecast":0.5`)), 500, "DATABASE_ERROR", "Failed to create forecast")
		wantError(t, h.do(session(w.outsider), "POST", "/forecasts", body(prop.ID, `,"forecast":0.5`)), 500, "DATABASE_ERROR", "Failed to create forecast")
		wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", body(2147483000, `,"forecast":0.5`)), 500, "DATABASE_ERROR", "Failed to create forecast")
	})
	t.Run("400 past the due date", func(t *testing.T) {
		past := time.Now().Add(-time.Minute)
		closed := d.CreateCompetitionProp(t, w.private.ID, testdb.PropOpts{ForecastsDueDate: &past})
		wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", body(closed.ID, `,"forecast":0.5`)), 400, "VALIDATION_ERROR",
			"Cannot create forecasts past the due date")
	})
	t.Run("400 for a choice prop", func(t *testing.T) {
		choice, _ := w.privateChoice(t, h, testdb.KindAnyOf)
		wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", body(choice.ID, `,"forecast":0.5`)), 400, "VALIDATION_ERROR",
			"Use the per-option form for this proposition")
	})
	t.Run("400 Invalid request body for a missing, null or mistyped member", func(t *testing.T) {
		other := w.privateProp(t, h)
		for _, b := range []string{body(other.ID, ``), body(other.ID, `,"forecast":null`), body(other.ID, `,"forecast":"0.5"`),
			`{"forecast":0.5}`, `{"prop_id":"1","forecast":0.5}`, `{"prop_id":1.5,"forecast":0.5}`} {
			wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", b), 400, "VALIDATION_ERROR", "Invalid request body")
		}
	})
}

func TestE22UpdateForecast(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	prop := w.privateProp(t, h)
	mine := d.CreateForecast(t, w.forecaster.ID, prop.ID, 0.3)
	path := "/forecasts/" + id(mine.ID)
	me := session(w.forecaster)

	t.Run("204", func(t *testing.T) {
		wantNoContent(t, h.do(me, "PATCH", path, `{"forecast":0.65}`))
		if row := h.forecastRow(t, mine.ID); *row.Forecast != 0.65 {
			t.Errorf("forecast = %v", *row.Forecast)
		}
	})
	t.Run("401 anonymous, with the signed-out text, before the body is judged", func(t *testing.T) {
		wantError(t, h.do(nil, "PATCH", path, `{"forecast":0.1}`), 401, "UNAUTHORIZED", "You've been signed out. Sign in again to send this.")
		wantError(t, h.do(nil, "PATCH", path, `{}`), 401, "UNAUTHORIZED", "You've been signed out. Sign in again to send this.")
	})
	t.Run("403 Unauthorized unless the body has exactly the one member forecast", func(t *testing.T) {
		for _, b := range []string{`{}`, `{"forecast":0.5,"user_id":1}`, `{"prop_id":1}`, `{"forecast":0.5,"extra":null}`} {
			wantError(t, h.do(me, "PATCH", path, b), 403, "UNAUTHORIZED", "Unauthorized")
		}
		if row := h.forecastRow(t, mine.ID); *row.Forecast != 0.65 {
			t.Errorf("forecast = %v", *row.Forecast)
		}
	})
	t.Run("400 Forecast not found for an unknown id and for one the caller cannot see", func(t *testing.T) {
		wantError(t, h.do(me, "PATCH", "/forecasts/2147483000", `{"forecast":0.5}`), 400, "VALIDATION_ERROR", "Forecast not found")
		wantError(t, h.do(session(w.outsider), "PATCH", path, `{"forecast":0.5}`), 400, "VALIDATION_ERROR", "Forecast not found")
	})
	// CHANGED ON PURPOSE (was "204 and nothing changes for someone else's
	// forecast the caller can see"): on an open prop nobody sees it.
	t.Run("400 Forecast not found for a fellow member's, while the prop is open; a site admin really changes it", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "PATCH", path, `{"forecast":0.01}`), 400, "VALIDATION_ERROR", "Forecast not found")
		if row := h.forecastRow(t, mine.ID); *row.Forecast != 0.65 {
			t.Errorf("a competition admin changed someone else's forecast to %v", *row.Forecast)
		}
		wantNoContent(t, h.do(session(w.siteAdmin), "PATCH", path, `{"forecast":0.02}`))
		if row := h.forecastRow(t, mine.ID); *row.Forecast != 0.02 {
			t.Errorf("forecast = %v, want the site admin's 0.02", *row.Forecast)
		}
	})
	t.Run("500 for a null forecast, refused by the database", func(t *testing.T) {
		wantError(t, h.do(me, "PATCH", path, `{"forecast":null}`), 500, "DATABASE_ERROR", "Failed to update forecast")
	})
	t.Run("400 Invalid request body for a mistyped forecast; 400 for a bad path id", func(t *testing.T) {
		wantError(t, h.do(me, "PATCH", path, `{"forecast":"x"}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(me, "PATCH", "/forecasts/abc", `{"forecast":0.5}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
	t.Run("400 past the due date, and for a choice prop's header", func(t *testing.T) {
		past := time.Now().Add(-time.Minute)
		closed := d.CreateCompetitionProp(t, w.private.ID, testdb.PropOpts{ForecastsDueDate: &past})
		old := d.CreateForecast(t, w.forecaster.ID, closed.ID, 0.5)
		wantError(t, h.do(me, "PATCH", "/forecasts/"+id(old.ID), `{"forecast":0.6}`), 400, "VALIDATION_ERROR", "Cannot update forecasts past the due date")
		choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
		header := d.CreateChoiceForecast(t, w.forecaster.ID, choice.ID, []testdb.OptionProbability{{OptionID: o[0].ID, Probability: 0.5}})
		wantError(t, h.do(me, "PATCH", "/forecasts/"+id(header.ID), `{"forecast":0.6}`), 400, "VALIDATION_ERROR", "Use the per-option form for this proposition")
	})
}

func TestE23SaveChoiceForecast(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop, o := w.privateChoice(t, h, testdb.KindOneOf)
	binary := w.privateProp(t, h)
	path := "/props/" + id(prop.ID) + "/choice-forecast"
	me := session(w.forecaster)
	body := func(a, b, c float64) string {
		return fmt.Sprintf(`{"probabilities":[{"option_id":%d,"probability":%v},{"option_id":%d,"probability":%v},{"option_id":%d,"probability":%v}]}`,
			o[0].ID, a, o[1].ID, b, o[2].ID, c)
	}

	t.Run("200 IdResponse; a re-save replaces the probabilities under the same id", func(t *testing.T) {
		out := object(t, h.do(me, "PUT", path, body(0.5, 0.25, 0.25)))
		wantMembers(t, out, "id")
		header := int64(wantNumber(t, out, "id"))
		if row := h.forecastRow(t, header); row == nil || row.UserID != w.forecaster.ID || row.Forecast != nil {
			t.Fatalf("header = %+v", row)
		}
		again := object(t, h.do(me, "PUT", path, body(1, 0, 0)))
		if int64(wantNumber(t, again, "id")) != header {
			t.Errorf("a re-save made a second header")
		}
		if got := h.probabilities(t, header); !reflect.DeepEqual(got, map[int64]float64{o[0].ID: 1, o[1].ID: 0, o[2].ID: 0}) {
			t.Errorf("probabilities = %v", got)
		}
	})
	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "PUT", path, body(1, 0, 0)), 401, "UNAUTHORIZED", "You must be logged in to forecast")
	})
	t.Run("404 for an unknown prop and for one the caller cannot see", func(t *testing.T) {
		wantError(t, h.do(me, "PUT", "/props/2147483000/choice-forecast", body(1, 0, 0)), 404, "NOT_FOUND", "Proposition not found")
		wantError(t, h.do(session(w.outsider), "PUT", path, body(1, 0, 0)), 404, "NOT_FOUND", "Proposition not found")
	})
	t.Run("400 for a yes/no prop", func(t *testing.T) {
		wantError(t, h.do(me, "PUT", "/props/"+id(binary.ID)+"/choice-forecast", body(1, 0, 0)), 400, "VALIDATION_ERROR",
			"This is a yes/no proposition; submit a single probability instead")
	})
	t.Run("400 with the validator's messages joined, and nothing written", func(t *testing.T) {
		wantError(t, h.do(me, "PUT", path, body(0.5, 0.25, 0.5)), 400, "VALIDATION_ERROR", "Probabilities for a pick-one prop must sum to 100%")
		partial := fmt.Sprintf(`{"probabilities":[{"option_id":%d,"probability":1.5},{"option_id":2147483000,"probability":0}]}`, o[0].ID)
		wantError(t, h.do(me, "PUT", path, partial), 400, "VALIDATION_ERROR", fmt.Sprintf(
			"Unknown option 2147483000; Missing probability for option %d; Missing probability for option %d; Probabilities must be between 0 and 1",
			o[1].ID, o[2].ID))
	})
	t.Run("400 past the due date", func(t *testing.T) {
		past := time.Now().Add(-time.Minute)
		closed, _ := h.DB.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{CompetitionID: &w.private.ID, ForecastsDueDate: &past})
		wantError(t, h.do(me, "PUT", "/props/"+id(closed.ID)+"/choice-forecast", `{"probabilities":[]}`), 400, "VALIDATION_ERROR",
			"Cannot save forecasts past the due date")
	})
	t.Run("400 Invalid request body without probabilities or with the wrong types", func(t *testing.T) {
		wantError(t, h.do(me, "PUT", path, `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(me, "PUT", path, `{"probabilities":[{"option_id":"a","probability":1}]}`), 400, "VALIDATION_ERROR", "Invalid request body")
	})
}

func TestE24UnforecastedProps(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	done := w.privateProp(t, h)
	owed := w.privateProp(t, h)
	voided := w.privateProp(t, h)
	d.CreateForecast(t, w.forecaster.ID, done.ID, 0.5)
	d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
	path := "/competitions/" + id(w.private.ID) + "/unforecasted-props"

	t.Run("200 VProp[]: the props that user has not forecast, voided ones left out", func(t *testing.T) {
		list := array(t, h.do(session(w.admin), "GET", path+"?user_id="+id(w.forecaster.ID), ""))
		if !reflect.DeepEqual(propIDs(list), []int64{owed.ID}) {
			t.Fatalf("ids = %v", propIDs(list))
		}
		wantMembers(t, list[0], vPropMembers...)
	})
	t.Run("[] for someone who cannot see the competition", func(t *testing.T) {
		if rec := h.do(session(w.outsider), "GET", path+"?user_id="+id(w.forecaster.ID), ""); rec.Code != 200 || rec.Body.String() != "[]\n" {
			t.Errorf("got %d %q", rec.Code, rec.Body.String())
		}
	})
	t.Run("400 without user_id, or with a bad one, or a bad path id", func(t *testing.T) {
		for _, p := range []string{path, path + "?user_id=me", path + "?user_id=null", "/competitions/x/unforecasted-props?user_id=1"} {
			wantError(t, h.do(session(w.admin), "GET", p, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
}

func TestE25PropsWithForecasts(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	binary := w.privateProp(t, h)
	bare := w.privateProp(t, h)
	choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
	personal := d.CreatePersonalProp(t, w.forecaster.ID, testdb.PropOpts{ForecastsDueDate: &w.future})
	d.CreatePersonalProp(t, w.outsider.ID, testdb.PropOpts{})
	mine := d.CreateForecast(t, w.forecaster.ID, binary.ID, 0.6)
	d.CreateForecast(t, w.admin.ID, binary.ID, 0.2)
	d.CreateChoiceForecast(t, w.forecaster.ID, choice.ID, []testdb.OptionProbability{
		{OptionID: o[0].ID, Probability: 0.8}, {OptionID: o[1].ID, Probability: 0.1}, {OptionID: o[2].ID, Probability: 0.3}})
	members := plus(vPropMembers, "user_forecast", "user_forecast_id", "community_average", "options")
	query := func(userID int64, competition string) string {
		return "/props/with-forecasts?user_id=" + id(userID) + "&competition_id=" + competition
	}

	t.Run("200 PropWithUserForecast[] for a competition", func(t *testing.T) {
		// Asked by a site admin, who sees everything while the props are
		// open, about the forecaster: the forecasts attached are the
		// requested user's.
		list := array(t, h.do(session(w.siteAdmin), "GET", query(w.forecaster.ID, id(w.private.ID)), ""))
		if !sameIDs(propIDs(list), binary.ID, bare.ID, choice.ID) {
			t.Fatalf("ids = %v", propIDs(list))
		}
		for _, p := range list {
			wantMembers(t, p, members...)
		}
		b := find(list, "prop_id", binary.ID)
		if wantNumber(t, b, "user_forecast") != 0.6 || int64(wantNumber(t, b, "user_forecast_id")) != mine.ID {
			t.Errorf("binary = %v", b)
		}
		if avg := wantNumber(t, b, "community_average"); avg < 0.3999 || avg > 0.4001 {
			t.Errorf("community_average = %v, want 0.4", avg)
		}
		if opts, ok := b["options"].([]any); !ok || len(opts) != 0 {
			t.Errorf("binary options = %#v, want []", b["options"])
		}
		n := find(list, "prop_id", bare.ID)
		if n["user_forecast"] != nil || n["user_forecast_id"] != nil || n["community_average"] != nil {
			t.Errorf("unforecast = %v", n)
		}
		c := find(list, "prop_id", choice.ID)
		if c["user_forecast"] != nil || c["user_forecast_id"] == nil || c["community_average"] != nil {
			t.Errorf("choice = %v", c)
		}
		opts := c["options"].([]any)
		if len(opts) != 3 {
			t.Fatalf("choice options = %v", opts)
		}
		first := opts[0].(map[string]any)
		wantMembers(t, first, optionSummaryMembers...)
		if wantNumber(t, first, "user_forecast") != 0.8 || wantNumber(t, first, "community_average") != 0.8 {
			t.Errorf("first option = %v", first)
		}
	})
	t.Run("while a prop is open, another user's forecast and the averages are null, not absent", func(t *testing.T) {
		list := array(t, h.do(session(w.admin), "GET", query(w.forecaster.ID, id(w.private.ID)), ""))
		if len(list) != 3 {
			t.Fatalf("ids = %v", propIDs(list))
		}
		for _, p := range list {
			wantMembers(t, p, members...)
			if p["user_forecast"] != nil || p["user_forecast_id"] != nil || p["community_average"] != nil {
				t.Errorf("prop = %v", p)
			}
			for _, o := range p["options"].([]any) {
				o := o.(map[string]any)
				wantMembers(t, o, optionSummaryMembers...)
				if o["user_forecast"] != nil || o["community_average"] != nil {
					t.Errorf("option = %v", o)
				}
			}
		}
	})
	t.Run("competition_id=null is that user's personal props", func(t *testing.T) {
		list := array(t, h.do(session(w.forecaster), "GET", query(w.forecaster.ID, "null"), ""))
		if !reflect.DeepEqual(propIDs(list), []int64{personal.ID}) {
			t.Errorf("ids = %v", propIDs(list))
		}
		if rec := h.do(session(w.forecaster), "GET", query(w.outsider.ID, "null"), ""); rec.Body.String() != "[]\n" {
			t.Errorf("someone else's personal props: %q", rec.Body.String())
		}
	})
	t.Run("400 unless both parameters are given and well typed", func(t *testing.T) {
		for _, p := range []string{"/props/with-forecasts", "/props/with-forecasts?user_id=" + id(w.forecaster.ID),
			"/props/with-forecasts?competition_id=null", query(w.forecaster.ID, "x"), "/props/with-forecasts?user_id=null&competition_id=null"} {
			wantError(t, h.do(session(w.forecaster), "GET", p, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
}

func TestE26RecentlyResolved(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	var resolved []int64
	for i := range 4 {
		p := w.privateProp(t, h)
		d.CreateForecast(t, w.forecaster.ID, p.ID, 0.5)
		r := d.CreateResolution(t, p.ID, i%2 == 0, testdb.ResolutionOpts{})
		if _, err := d.Owner.Exec(ctx, `UPDATE resolutions SET updated_at = now() - make_interval(hours => $2) WHERE id = $1`, r.ID, 10-i); err != nil {
			t.Fatal(err)
		}
		resolved = append(resolved, p.ID)
	}
	choice, o := w.privateChoice(t, h, testdb.KindOneOf)
	d.CreateChoiceForecast(t, w.forecaster.ID, choice.ID, []testdb.OptionProbability{
		{OptionID: o[0].ID, Probability: 1}, {OptionID: o[1].ID, Probability: 0}, {OptionID: o[2].ID, Probability: 0}})
	d.CreateChoiceResolution(t, choice.ID, []testdb.OptionOutcome{
		{OptionID: o[0].ID, Outcome: false}, {OptionID: o[1].ID, Outcome: true}, {OptionID: o[2].ID, Outcome: false}}, testdb.ResolutionOpts{})
	voided := w.privateProp(t, h)
	d.CreateForecast(t, w.forecaster.ID, voided.ID, 0.5)
	d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
	open := w.privateProp(t, h)
	d.CreateForecast(t, w.forecaster.ID, open.ID, 0.5)
	path := "/forecasts/recently-resolved?user_id=" + id(w.forecaster.ID)

	t.Run("200 ForecastWithOptions[], newest resolution first, three by default", func(t *testing.T) {
		list := array(t, h.do(session(w.admin), "GET", path, ""))
		if got := propIDs(list); !reflect.DeepEqual(got, []int64{choice.ID, resolved[3], resolved[2]}) {
			t.Fatalf("props = %v", got)
		}
		for _, f := range list {
			wantMembers(t, f, plus(vForecastMembers, "options")...)
		}
		opts := list[0]["options"].([]any)
		if len(opts) != 3 {
			t.Fatalf("options = %v", opts)
		}
		second := opts[1].(map[string]any)
		wantMembers(t, second, optionSummaryMembers...)
		if second["outcome"] != true || wantNumber(t, second, "user_forecast") != 0 {
			t.Errorf("second option = %v", second)
		}
		if wantNumber(t, list[0], "score") != 1 {
			t.Errorf("score = %v", list[0]["score"])
		}
		if bin, ok := list[1]["options"].([]any); !ok || len(bin) != 0 {
			t.Errorf("binary options = %#v, want []", list[1]["options"])
		}
	})
	t.Run("limit", func(t *testing.T) {
		if list := array(t, h.do(session(w.admin), "GET", path+"&limit=1", "")); len(list) != 1 || propIDs(list)[0] != choice.ID {
			t.Errorf("limit=1: %v", propIDs(list))
		}
		// 100 is the maximum (TestE26LimitMaximum); voided and unresolved
		// props never appear.
		if list := array(t, h.do(session(w.admin), "GET", path+"&limit=100", "")); len(list) != 5 {
			t.Errorf("limit=100: %v", propIDs(list))
		}
	})
	t.Run("400 for a limit that is not a positive integer, and without user_id", func(t *testing.T) {
		for _, p := range []string{path + "&limit=0", path + "&limit=-1", path + "&limit=x", path + "&limit=", "/forecasts/recently-resolved",
			"/forecasts/recently-resolved?user_id=x"} {
			wantError(t, h.do(session(w.admin), "GET", p, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
	t.Run("[] for someone who cannot see the props", func(t *testing.T) {
		if rec := h.do(nil, "GET", path, ""); rec.Code != 200 || rec.Body.String() != "[]\n" {
			t.Errorf("got %d %q", rec.Code, rec.Body.String())
		}
	})
}
