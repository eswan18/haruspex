package api_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func TestBenchmarkImportAndReveal(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	comp := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(time.Hour)})
	open := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	closed := d.CreateCompetitionProp(t, comp.ID, testdb.PropOpts{})
	d.CreateResolution(t, closed.ID, true, testdb.ResolutionOpts{})
	path := "/competitions/" + id(comp.ID) + "/benchmarks"
	write := opstest.BearerCaller(admin, ops.ScopeWrite)
	body := fmt.Sprintf(`{"name":"Baseline","forecasts":[{"prop_id":%d,"forecast":0,"notes":"Hidden"},{"prop_id":%d,"forecast":0.5,"notes":"Released"}]}`, open.ID, closed.ID)
	wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "POST", path, body), 403, "UNAUTHORIZED", "Insufficient scope")
	wantError(t, h.do(session(member), "POST", path, body), 403, "UNAUTHORIZED", "Only competition admins can manage benchmarks")
	privatePath := "/competitions/" + id(private.ID) + "/benchmarks"
	wantError(t, h.do(session(admin), "POST", privatePath, body), 403, "UNAUTHORIZED", "Only competition admins can manage benchmarks")
	wantError(t, h.do(write, "POST", privatePath, body), 404, "NOT_FOUND", "Competition not found")
	b := object(t, h.do(write, "POST", path, body))
	target := path + "/" + id(int64(b["id"].(float64))) + "/forecasts"
	read := func(c *ops.Caller, manage bool) map[string]any {
		return array(t, h.do(c, "GET", fmt.Sprintf("%s?manage=%t", path, manage), ""))[0]
	}
	adminView := read(session(admin), true)
	if len(adminView["forecasts"].([]any)) != 2 {
		t.Fatalf("admin forecasts: %v", adminView)
	}
	wantError(t, h.do(session(member), "GET", path+"?manage=true", ""), 403, "UNAUTHORIZED", "Only competition admins can manage benchmarks")
	check := func(score float64) {
		t.Helper()
		view := read(session(member), false)
		rows := view["forecasts"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["notes"] != "Released" || view["score"] != score || view["scored"] != 1.0 {
			t.Fatalf("released forecasts: %v", view)
		}
	}
	check(0.25)
	invalid := fmt.Sprintf(`{"forecasts":[{"prop_id":%d,"forecast":1},{"prop_id":%d,"forecast":2}]}`, closed.ID, open.ID)
	if r := h.do(write, "PUT", target, invalid); r.Code != 400 {
		t.Fatalf("invalid batch: %d %s", r.Code, r.Body)
	}
	check(0.25)
	corrected := fmt.Sprintf(`{"forecasts":[{"prop_id":%d,"forecast":1,"notes":"Released"}]}`, closed.ID)
	for range 2 {
		wantNoContent(t, h.do(write, "PUT", target, corrected))
	}
	check(0)
	d.AddMember(t, private.ID, member.ID, testdb.RoleAdmin)
	object(t, h.do(opstest.BearerCaller(member, ops.ScopeWrite), "POST", privatePath, `{"name":"Private baseline"}`))
}

func TestBenchmarkChoiceVisibilityAndScoring(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	reader := d.CreateUser(t, testdb.UserOpts{})
	c := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(time.Hour)})
	base := "/competitions/" + id(c.ID) + "/benchmarks"
	for _, kind := range []string{testdb.KindOneOf, testdb.KindAnyOf} {
		t.Run(kind, func(t *testing.T) {
			p, options := d.CreateChoiceProp(t, kind, []string{"First", "Second", "Third"}, testdb.PropOpts{CompetitionID: &c.ID})
			forecast := d.CreateChoiceForecast(t, reader.ID, p.ID, []testdb.OptionProbability{
				{OptionID: options[0].ID, Probability: 0.2}, {OptionID: options[1].ID, Probability: 0.3}, {OptionID: options[2].ID, Probability: 0.5},
			})
			body := fmt.Sprintf(`{"name":"%s","forecasts":[{"prop_id":%d,"probabilities":[{"option_id":%d,"probability":0.2},{"option_id":%d,"probability":0.3},{"option_id":%d,"probability":0.5}],"notes":"Choice reasoning"}]}`, kind, p.ID, options[0].ID, options[1].ID, options[2].ID)
			object(t, h.do(session(admin), "POST", base, body))
			// Query tables directly so endpoint filtering cannot mask a broken policy.
			count := func(userID int64, wantHeaders, wantOptions int) {
				t.Helper()
				var headers, probabilities int
				err := d.App.WithRLS(ctx, db.User(userID), func(tx pgx.Tx) error {
					return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM benchmark_forecasts WHERE prop_id=$1), (SELECT count(*) FROM benchmark_probabilities WHERE prop_id=$1)`, p.ID).Scan(&headers, &probabilities)
				})
				if err != nil || headers != wantHeaders || probabilities != wantOptions {
					t.Fatalf("visible headers/options %d/%d, expected %d/%d: %v", headers, probabilities, wantHeaders, wantOptions, err)
				}
			}
			count(reader.ID, 0, 0)
			count(admin.ID, 1, 3)
			if _, err := d.Owner.Exec(ctx, `UPDATE props SET forecasts_due_date=now() WHERE id=$1`, p.ID); err != nil {
				t.Fatal(err)
			}
			count(reader.ID, 1, 3)
			d.CreateChoiceResolution(t, p.ID, []testdb.OptionOutcome{
				{OptionID: options[0].ID, Outcome: true}, {OptionID: options[1].ID, Outcome: false}, {OptionID: options[2].ID, Outcome: false},
			}, testdb.ResolutionOpts{})
			var equal bool
			if err := d.Owner.QueryRow(ctx, `SELECT abs(f.score - b.score) < 1e-12 FROM v_benchmark_forecasts b JOIN v_forecasts f USING(prop_id) WHERE f.forecast_id=$1`, forecast.ID).Scan(&equal); err != nil || !equal {
				t.Fatalf("score parity %v: %v", equal, err)
			}
		})
	}
}

func TestUpdateBenchmarkDetails(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	member := d.CreateUser(t, testdb.UserOpts{})
	competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
	other := d.CreateCompetition(t, testdb.CompetitionOpts{})
	path := "/competitions/" + id(competition.ID) + "/benchmarks"
	write := opstest.BearerCaller(admin, ops.ScopeWrite)
	b := object(t, h.do(write, "POST", path, `{"name":"Original","description":"Setup"}`))
	object(t, h.do(write, "POST", path, `{"name":"Taken"}`))
	bid := id(int64(b["id"].(float64)))
	target := path + "/" + bid
	wantError(t, h.do(session(member), "PATCH", target, `{"name":"Other"}`), 403, "UNAUTHORIZED", "Only competition admins can manage benchmarks")
	wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "PATCH", target, `{"name":"Other"}`), 403, "UNAUTHORIZED", "Insufficient scope")
	wantError(t, h.do(write, "PATCH", "/competitions/"+id(other.ID)+"/benchmarks/"+bid, `{"name":"Other"}`), 404, "NOT_FOUND", "Benchmark not found")
	wantError(t, h.do(write, "PATCH", target, `{"description":"Bad","name":"Taken"}`), 400, "VALIDATION_ERROR", "A benchmark with that name already exists in this competition")
	wantError(t, h.do(write, "PATCH", target, `{"name":" "}`), 400, "VALIDATION_ERROR", "Enter a benchmark name")
	wantNoContent(t, h.do(write, "PATCH", target, `{"name":" Renamed "}`))
	check := func(description string) {
		t.Helper()
		rows := array(t, h.do(session(member), "GET", path, ""))
		for _, row := range rows {
			if row["id"] == b["id"] && row["name"] == "Renamed" && row["description"] == description {
				return
			}
		}
		t.Fatalf("missing updated benchmark in %v", rows)
	}
	check("Setup")
	wantNoContent(t, h.do(write, "PATCH", target, `{"description":""}`))
	check("")
}
