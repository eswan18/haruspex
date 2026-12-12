package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The decoder's required and null rules (API.md section 1.4) hold in every
// object of a request body that has a type of section 3, not only at the
// top. Before they did, an item that left out a value-typed member was
// decoded with that member's zero value and nothing said so: an E23 item
// {"option_id": N} recorded probability 0, and an E27 item recorded outcome
// false. These tests ask the handlers, which is where the rule lives.

// choiceItems is the E23 or E27 body for the three options, with item i
// written as given and the others carrying member: value.
func choiceItems(list string, o []testdb.PropOption, member string, values [3]string, i int, item string) string {
	var parts [3]string
	for k := range o[:3] {
		parts[k] = fmt.Sprintf(`{"option_id":%d,%q:%s}`, o[k].ID, member, values[k])
	}
	parts[i] = item
	return fmt.Sprintf(`{%q:[%s,%s,%s]}`, list, parts[0], parts[1], parts[2])
}

func TestE23ProbabilityMustBePresentInEveryItem(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	me := session(w.forecaster)
	saved := func(t *testing.T, propID int64) bool {
		t.Helper()
		var n int
		if err := h.DB.Owner.QueryRow(ctx, `SELECT count(*) FROM forecasts WHERE prop_id = $1`, propID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}

	for _, tc := range []struct {
		kind   string
		values [3]string
		// what the item with no probability used to come to: for a pick-one
		// prop the others summing to 1 made it pass the sum rule as a 0;
		// a pick-several prop has no sum rule, so it always passed.
		before string
	}{
		{testdb.KindOneOf, [3]string{"0", "0.6", "0.4"}, "saved, with the first option at 0"},
		{testdb.KindAnyOf, [3]string{"0", "0.9", "0.7"}, "saved, with the first option at 0"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			prop, o := w.privateChoice(t, h, tc.kind)
			path := "/props/" + id(prop.ID) + "/choice-forecast"
			for _, item := range []string{
				fmt.Sprintf(`{"option_id":%d}`, o[0].ID),
				fmt.Sprintf(`{"option_id":%d,"probability":null}`, o[0].ID),
			} {
				body := choiceItems("probabilities", o, "probability", tc.values, 0, item)
				wantError(t, h.do(me, "PUT", path, body), 400, "VALIDATION_ERROR", "Invalid request body")
				if saved(t, prop.ID) {
					t.Fatalf("%s: a forecast was saved (before the fix: %s)", body, tc.before)
				}
			}
			// The same body with the value present is accepted.
			wantOK := choiceItems("probabilities", o, "probability", tc.values, 0, fmt.Sprintf(`{"option_id":%d,"probability":0}`, o[0].ID))
			if rec := h.do(me, "PUT", path, wantOK); rec.Code != 200 {
				t.Fatalf("with every probability: %d %s", rec.Code, rec.Body)
			}
		})
	}

	t.Run("one_of: a missing value the rest do not make up was refused before too, by the sum rule", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindOneOf)
		path := "/props/" + id(prop.ID) + "/choice-forecast"
		body := choiceItems("probabilities", o, "probability", [3]string{"", "0.3", "0.3"}, 0, fmt.Sprintf(`{"option_id":%d}`, o[0].ID))
		// Before the fix: "Probabilities for a pick-one prop must sum to 100%".
		wantError(t, h.do(me, "PUT", path, body), 400, "VALIDATION_ERROR", "Invalid request body")
	})
	t.Run("an item without its option id, and a null item", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindAnyOf)
		path := "/props/" + id(prop.ID) + "/choice-forecast"
		values := [3]string{"0.5", "0.5", "0.5"}
		// Before the fix both were "Unknown option 0; Missing probability for option N".
		wantError(t, h.do(me, "PUT", path, choiceItems("probabilities", o, "probability", values, 0, `{"probability":0.5}`)),
			400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(me, "PUT", path, choiceItems("probabilities", o, "probability", values, 0, `null`)),
			400, "VALIDATION_ERROR", "Invalid request body")
	})
}

func TestE27OutcomeMustBePresentInEveryItem(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	admin := session(w.admin)

	for _, tc := range []struct {
		kind   string
		values [3]string
	}{
		// Before the fix the item with no outcome resolved as false: the
		// pick-one prop's "exactly one true" was met by the other two, and a
		// pick-several prop has no such rule.
		{testdb.KindOneOf, [3]string{"", "true", "false"}},
		{testdb.KindAnyOf, [3]string{"", "true", "true"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			prop, o := w.privateChoice(t, h, tc.kind)
			path := "/props/" + id(prop.ID) + "/resolution"
			for _, item := range []string{
				fmt.Sprintf(`{"option_id":%d}`, o[0].ID),
				fmt.Sprintf(`{"option_id":%d,"outcome":null}`, o[0].ID),
			} {
				body := choiceItems("outcomes", o, "outcome", tc.values, 0, item)
				wantError(t, h.do(admin, "PUT", path, body), 400, "VALIDATION_ERROR", "Invalid request body")
				if r := h.resolutionOf(t, prop.ID); r != nil {
					t.Fatalf("%s: the prop was resolved, outcomes %v", body, h.outcomes(t, prop.ID))
				}
			}
			wantNoContent(t, h.do(admin, "PUT", path,
				choiceItems("outcomes", o, "outcome", tc.values, 0, fmt.Sprintf(`{"option_id":%d,"outcome":false}`, o[0].ID))))
		})
	}

	t.Run("an item without its option id, and a null item", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindAnyOf)
		path := "/props/" + id(prop.ID) + "/resolution"
		values := [3]string{"true", "true", "true"}
		wantError(t, h.do(admin, "PUT", path, choiceItems("outcomes", o, "outcome", values, 0, `{"outcome":true}`)),
			400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(admin, "PUT", path, choiceItems("outcomes", o, "outcome", values, 0, `null`)),
			400, "VALIDATION_ERROR", "Invalid request body")
	})
	t.Run("a null outcomes list is still absent", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", "/props/"+id(prop.ID)+"/resolution", `{"resolution":true,"outcomes":null}`))
	})
}

func TestE19LabelItemsNeedBothMembers(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop, o := w.privateChoice(t, h, testdb.KindOneOf)
	path := "/props/" + id(prop.ID) + "/options"
	with := func(first string) string {
		return fmt.Sprintf(`{"options":[%s,{"id":%d,"text":"B"},{"id":%d,"text":"C"}]}`, first, o[1].ID, o[2].ID)
	}
	// Both were refused before, by the operation: a missing text as the
	// field error "Options cannot be blank", a missing id as "Options cannot
	// be added or removed; only their labels can change".
	for _, first := range []string{
		fmt.Sprintf(`{"id":%d}`, o[0].ID),
		fmt.Sprintf(`{"id":%d,"text":null}`, o[0].ID),
		`{"text":"A"}`,
		`null`,
	} {
		wantError(t, h.do(session(w.admin), "PUT", path, with(first)), 400, "VALIDATION_ERROR", "Invalid request body")
	}
	wantNoContent(t, h.do(session(w.admin), "PUT", path, with(fmt.Sprintf(`{"id":%d,"text":"A"}`, o[0].ID))))
}

func TestBenchmarkRowsNeedTheirRequiredMembers(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	c := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(time.Hour)})
	p, o := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"First", "Second"}, testdb.PropOpts{CompetitionID: &c.ID})
	path := "/competitions/" + id(c.ID) + "/benchmarks"
	row := func(first string) string {
		return fmt.Sprintf(`{"name":"Rows","forecasts":[{"prop_id":%d,"probabilities":[%s,{"option_id":%d,"probability":0.5}]}]}`, p.ID, first, o[1].ID)
	}

	// probability may be absent or null (BenchmarkInputOption): both reach
	// the operation, which refuses them with the message that names the row.
	wantError(t, h.do(session(admin), "POST", path, row(fmt.Sprintf(`{"option_id":%d}`, o[0].ID))), 400, "VALIDATION_ERROR",
		fmt.Sprintf("Row 1 (prop %d): missing option probability", p.ID))
	wantError(t, h.do(session(admin), "POST", path, row(fmt.Sprintf(`{"option_id":%d,"probability":null}`, o[0].ID))), 400, "VALIDATION_ERROR",
		fmt.Sprintf("Row 1 (prop %d): missing option probability", p.ID))
	wantError(t, h.do(session(admin), "POST", path, row(`{"probability":0.5}`)), 400, "VALIDATION_ERROR", "Invalid request body")
	wantError(t, h.do(session(admin), "POST", path, `{"name":"Rows","forecasts":[{"forecast":0.5}]}`), 400, "VALIDATION_ERROR", "Invalid request body")
	var n int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM benchmarks WHERE competition_id = $1`, c.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("benchmarks written: %d, %v", n, err)
	}
	object(t, h.do(session(admin), "POST", path, row(fmt.Sprintf(`{"option_id":%d,"probability":0.5}`, o[0].ID))))
}
