package api_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

// A body's member names have one reading: the handlers check members by
// exact name, and encoding/json would match a key to a field ignoring case
// and let a later duplicate win, so a body where the two could differ is
// refused with the generic 400 before anything runs (httpx.DecodeJSONBody).
// Each case would otherwise have checked one value and stored another, or
// stored something the check never saw.
func TestBodyMemberNamesHaveOneReading(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	const invalid = "Invalid request body"

	t.Run("E5 PATCH, decodeBody: a null name hidden behind another spelling never reaches the column", func(t *testing.T) {
		c := d.CreateCompetition(t, testdb.CompetitionOpts{})
		path := "/competitions/" + id(c.ID)
		for _, body := range []string{
			`{"name":"Looks fine","NAME":null}`, // passed the null check on "name", then decoded as null
			`{"NAME":null,"name":"Looks fine"}`,
			`{"name":"Looks fine","name":null}`,
			`{"Name":null}`, // a required/null check by exact name never saw it
			`{"name":"Looks fine","End_Date":null}`,
		} {
			wantError(t, h.do(session(w.siteAdmin), "PATCH", path, body), 400, "VALIDATION_ERROR", invalid)
		}
		_, name, _, _, end, _ := h.competitionRow(t, "id = $1", c.ID)
		if name != c.Name || end == nil || !end.Equal(*c.EndDate) {
			t.Errorf("row changed: %q %v", name, end)
		}
		// The exact spelling still works.
		wantNoContent(t, h.do(session(w.siteAdmin), "PATCH", path, `{"name":"Renamed exactly"}`))
	})

	t.Run("E17 PATCH, raw member names, Optional members: the members the operation is told are what was decoded", func(t *testing.T) {
		prop := d.CreateCompetitionProp(t, w.private.ID, testdb.PropOpts{Notes: testdb.Ptr("kept notes"), ForecastsDueDate: &w.future})
		path := "/props/" + id(prop.ID)
		for _, body := range []string{
			`{"text":"A long enough text","TEXT":null}`,
			`{"Notes":null}`,
			`{"notes":"x","notes":null}`,
		} {
			wantError(t, h.do(session(w.admin), "PATCH", path, body), 400, "VALIDATION_ERROR", invalid)
		}
		if row := h.propRow(t, prop.ID); row.Text != prop.Text || row.Notes == nil || *row.Notes != "kept notes" {
			t.Errorf("row = %+v", row)
		}
		// A member that matches no field is still only an unknown member
		// (and kind is still refused by its exact name, as before).
		wantNoContent(t, h.do(session(w.admin), "PATCH", path, `{"text":"A long enough text","Kind":"one_of"}`))
		wantError(t, h.do(session(w.admin), "PATCH", path, `{"kind":"one_of"}`), 400, "VALIDATION_ERROR", "The kind of a proposition cannot be changed")
	})

	t.Run("E21 POST, decodeBody: two spellings of the probability", func(t *testing.T) {
		prop := w.privateProp(t, h)
		body := fmt.Sprintf(`{"prop_id":%d,"forecast":0.5,"FORECAST":0.9}`, prop.ID)
		wantError(t, h.do(session(w.forecaster), "POST", "/forecasts", body), 400, "VALIDATION_ERROR", invalid)
		var n int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, prop.ID).Scan(&n); err != nil || n != 0 {
			t.Errorf("forecasts = %d (%v)", n, err)
		}
	})

	t.Run("E22 PATCH, raw member names: a second spelling of forecast is the generic 400, no longer the operation's 403", func(t *testing.T) {
		prop := w.privateProp(t, h)
		mine := d.CreateForecast(t, w.forecaster.ID, prop.ID, 0.3)
		path := "/forecasts/" + id(mine.ID)
		for _, body := range []string{`{"Forecast":0.9}`, `{"forecast":0.5,"FORECAST":null}`} {
			wantError(t, h.do(session(w.forecaster), "PATCH", path, body), 400, "VALIDATION_ERROR", invalid)
		}
		if row := h.forecastRow(t, mine.ID); *row.Forecast != 0.3 {
			t.Errorf("forecast = %v", *row.Forecast)
		}
	})

	t.Run("E23 PUT, a nested array: inside each probability too", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindOneOf)
		path := "/props/" + id(prop.ID) + "/choice-forecast"
		for _, body := range []string{
			fmt.Sprintf(`{"probabilities":[{"option_id":%d,"probability":0.2,"PROBABILITY":1},{"option_id":%d,"probability":0.4},{"option_id":%d,"probability":0.4}]}`, o[0].ID, o[1].ID, o[2].ID),
			fmt.Sprintf(`{"probabilities":[{"option_id":%d,"probability":1},{"option_id":%d,"probability":0},{"Option_ID":%d,"probability":0}]}`, o[0].ID, o[1].ID, o[2].ID),
			fmt.Sprintf(`{"probabilities":[{"option_id":%d,"option_id":%d,"probability":1},{"option_id":%d,"probability":0}]}`, o[0].ID, o[1].ID, o[2].ID),
			fmt.Sprintf(`{"Probabilities":[{"option_id":%d,"probability":1}]}`, o[0].ID),
		} {
			wantError(t, h.do(session(w.forecaster), "PUT", path, body), 400, "VALIDATION_ERROR", invalid)
		}
		var n int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, prop.ID).Scan(&n); err != nil || n != 0 {
			t.Errorf("forecasts = %d (%v)", n, err)
		}
	})

	t.Run("E27 PUT, a nested array: inside each outcome too", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindOneOf)
		path := "/props/" + id(prop.ID) + "/resolution"
		body := fmt.Sprintf(`{"outcomes":[{"option_id":%d,"outcome":true,"Outcome":false},{"option_id":%d,"outcome":false},{"option_id":%d,"outcome":false}]}`,
			o[0].ID, o[1].ID, o[2].ID)
		wantError(t, h.do(session(w.admin), "PUT", path, body), 400, "VALIDATION_ERROR", invalid)
		wantError(t, h.do(session(w.admin), "PUT", path, `{"voided":true,"Voided":false}`), 400, "VALIDATION_ERROR", invalid)
		if r := h.resolutionOf(t, prop.ID); r != nil {
			t.Errorf("resolution written: %+v", r)
		}
	})

	t.Run("E19 PUT, a nested array: inside each option label too", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindOneOf)
		path := "/props/" + id(prop.ID) + "/options"
		body := fmt.Sprintf(`{"options":[{"id":%d,"text":"One","TEXT":""},{"id":%d,"text":"Two"},{"id":%d,"text":"Three"}]}`, o[0].ID, o[1].ID, o[2].ID)
		wantError(t, h.do(session(w.admin), "PUT", path, body), 400, "VALIDATION_ERROR", invalid)
		if got := h.optionTexts(t, prop.ID); !reflect.DeepEqual(got, []string{"Alpha", "Beta", "Gamma"}) {
			t.Errorf("options = %v", got)
		}
	})
}
