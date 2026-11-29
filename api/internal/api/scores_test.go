package api_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// scoresWorld resolves one yes/no prop and one choice prop in the private
// competition, both forecast by the forecaster, and one prop in the public
// one.
type scoresWorld struct {
	world
	binary, choice, publicProp testdb.Prop
}

func newScoresWorld(t *testing.T, h *harness) scoresWorld {
	t.Helper()
	d := h.DB
	w := scoresWorld{world: newWorld(t, h)}
	w.binary = w.privateProp(t, h)
	d.CreateForecast(t, w.forecaster.ID, w.binary.ID, 0.8)
	d.CreateResolution(t, w.binary.ID, true, testdb.ResolutionOpts{})
	var o []testdb.PropOption
	w.choice, o = w.privateChoice(t, h, testdb.KindAnyOf)
	d.CreateChoiceForecast(t, w.forecaster.ID, w.choice.ID, []testdb.OptionProbability{
		{OptionID: o[0].ID, Probability: 0.5}, {OptionID: o[1].ID, Probability: 0.5}, {OptionID: o[2].ID, Probability: 0.5}})
	d.CreateChoiceResolution(t, w.choice.ID, []testdb.OptionOutcome{
		{OptionID: o[0].ID, Outcome: true}, {OptionID: o[1].ID, Outcome: false}, {OptionID: o[2].ID, Outcome: false}}, testdb.ResolutionOpts{})
	// The admin forecast only one of the two: incomplete.
	d.CreateForecast(t, w.admin.ID, w.binary.ID, 0.6)
	w.publicProp = d.CreateCompetitionProp(t, w.public.ID, testdb.PropOpts{})
	d.CreateForecast(t, w.forecaster.ID, w.publicProp.ID, 0.5)
	d.CreateResolution(t, w.publicProp.ID, false, testdb.ResolutionOpts{})
	return w
}

func TestE46CompetitionScores(t *testing.T) {
	h := newHarness(t)
	w := newScoresWorld(t, h)
	path := "/competitions/" + id(w.private.ID) + "/scores"

	t.Run("200 with the three lists, snake_case, numbers as numbers", func(t *testing.T) {
		out := object(t, h.do(session(w.forecaster), "GET", path, ""))
		wantMembers(t, out, "overall_scores", "category_scores", "incomplete_user_ids")
		overall := out["overall_scores"].([]any)
		if len(overall) != 2 {
			t.Fatalf("overall_scores = %v", overall)
		}
		for _, row := range overall {
			o := row.(map[string]any)
			wantMembers(t, o, "user_id", "user_name", "score")
			wantNumber(t, o, "score")
		}
		categories := out["category_scores"].([]any)
		if len(categories) != 2 {
			t.Fatalf("category_scores = %v", categories)
		}
		wantMembers(t, categories[0].(map[string]any), "user_id", "user_name", "category_id", "score")
		incomplete := out["incomplete_user_ids"].([]any)
		if len(incomplete) != 1 || int64(incomplete[0].(float64)) != w.admin.ID {
			t.Errorf("incomplete_user_ids = %v, want [%d]", incomplete, w.admin.ID)
		}
	})
	t.Run("exclude_incomplete=true filters the score lists and not incomplete_user_ids", func(t *testing.T) {
		out := object(t, h.do(session(w.forecaster), "GET", path+"?exclude_incomplete=true", ""))
		overall := out["overall_scores"].([]any)
		if len(overall) != 1 || int64(overall[0].(map[string]any)["user_id"].(float64)) != w.forecaster.ID {
			t.Errorf("overall_scores = %v", overall)
		}
		if len(out["category_scores"].([]any)) != 1 || len(out["incomplete_user_ids"].([]any)) != 1 {
			t.Errorf("body = %v", out)
		}
		unfiltered := object(t, h.do(session(w.forecaster), "GET", path+"?exclude_incomplete=false", ""))
		if len(unfiltered["overall_scores"].([]any)) != 2 {
			t.Errorf("exclude_incomplete=false filtered: %v", unfiltered)
		}
	})
	t.Run("an unknown competition and one the caller is not in are 200 with three empty arrays, never null", func(t *testing.T) {
		const empty = `{"overall_scores":[],"category_scores":[],"incomplete_user_ids":[]}` + "\n"
		for _, p := range []string{"/competitions/2147483000/scores", path} {
			rec := h.do(session(w.outsider), "GET", p, "")
			if rec.Code != 200 || rec.Body.String() != empty {
				t.Errorf("GET %s = %d %s", p, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", path, ""), 401, "UNAUTHORIZED", "You must be logged in to view competition scores")
		wantError(t, h.do(session(w.forecaster), "GET", path+"?exclude_incomplete=yes", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		wantError(t, h.do(session(w.forecaster), "GET", path+"?exclude_incomplete=true&exclude_incomplete=false", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		wantError(t, h.do(session(w.forecaster), "GET", "/competitions/abc/scores", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

func TestE47UserScoreBreakdown(t *testing.T) {
	h := newHarness(t)
	w := newScoresWorld(t, h)
	path := "/competitions/" + id(w.private.ID) + "/scores/users/"

	t.Run("200 with every member, null where there is no value", func(t *testing.T) {
		out := object(t, h.do(session(w.admin), "GET", path+id(w.forecaster.ID), ""))
		wantMembers(t, out, "user_id", "user_name", "overall_score", "category_scores", "forecast_scores")
		wantNumber(t, out, "overall_score")
		forecasts := out["forecast_scores"].([]any)
		if len(forecasts) != 2 {
			t.Fatalf("forecast_scores = %v", forecasts)
		}
		members := []string{"forecast_id", "prop_id", "prop_text", "category_id", "category_name", "kind", "forecast", "resolution", "score", "options"}
		binary, choice := forecasts[0].(map[string]any), forecasts[1].(map[string]any)
		wantMembers(t, binary, members...)
		wantMembers(t, choice, members...)
		if binary["kind"] != "binary" || binary["forecast"] != 0.8 || binary["resolution"] != true || len(binary["options"].([]any)) != 0 {
			t.Errorf("binary = %v", binary)
		}
		wantNumber(t, binary, "score")
		if choice["kind"] != "any_of" || choice["forecast"] != nil || choice["resolution"] != nil {
			t.Errorf("choice = %v", choice)
		}
		options := choice["options"].([]any)
		if len(options) != 3 {
			t.Fatalf("options = %v", options)
		}
		first := options[0].(map[string]any)
		wantMembers(t, first, "text", "user_forecast", "outcome")
		if first["text"] != "Alpha" || first["user_forecast"] != 0.5 || first["outcome"] != true {
			t.Errorf("first option = %v", first)
		}
		wantMembers(t, out["category_scores"].([]any)[0].(map[string]any), "user_id", "user_name", "category_id", "score")
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "GET", path+id(w.forecaster.ID), ""), 401, "UNAUTHORIZED", "You must be logged in to view user scores")
		const none = "User not found or has no scores for this competition"
		wantError(t, h.do(session(w.outsider), "GET", path+id(w.forecaster.ID), ""), 404, "NOT_FOUND", none)
		wantError(t, h.do(session(w.admin), "GET", path+id(w.outsider.ID), ""), 404, "NOT_FOUND", none)
		wantError(t, h.do(session(w.admin), "GET", path+"x", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

// Bearer callers on the score endpoints: the read scope, and the member
// view (a site admin's token sees a private competition's scores only as a
// member of it; their session is unchanged).
func TestBearerScores(t *testing.T) {
	h := newHarness(t)
	w := newScoresWorld(t, h)
	scores := "/competitions/" + id(w.private.ID) + "/scores"
	breakdown := scores + "/users/" + id(w.forecaster.ID)
	const none = "User not found or has no scores for this competition"

	t.Run("a GET needs haruspex:read", func(t *testing.T) {
		write := opstest.BearerCaller(w.forecaster, ops.ScopeWrite)
		read := opstest.BearerCaller(w.forecaster, ops.ScopeRead)
		for _, p := range []string{scores, breakdown} {
			wantError(t, h.do(write, "GET", p, ""), 403, "UNAUTHORIZED", "Insufficient scope")
			object(t, h.do(read, "GET", p, ""))
		}
	})
	t.Run("a site admin who is not a member: the session sees the private competition, the bearer token does not", func(t *testing.T) {
		asSession := object(t, h.do(session(w.siteAdmin), "GET", scores, ""))
		if len(asSession["overall_scores"].([]any)) != 2 {
			t.Errorf("session = %v", asSession)
		}
		object(t, h.do(session(w.siteAdmin), "GET", breakdown, ""))

		bearer := opstest.BearerCaller(w.siteAdmin, ops.ScopeRead)
		rec := h.do(bearer, "GET", scores, "")
		missing := h.do(bearer, "GET", "/competitions/2147483000/scores", "")
		if rec.Code != 200 || rec.Body.String() != missing.Body.String() || len(object(t, rec)["overall_scores"].([]any)) != 0 {
			t.Errorf("bearer = %d %s, a missing competition = %s", rec.Code, rec.Body.String(), missing.Body.String())
		}
		wantError(t, h.do(bearer, "GET", breakdown, ""), 404, "NOT_FOUND", none)
		// A public competition is in everyone's member view.
		public := object(t, h.do(bearer, "GET", "/competitions/"+id(w.public.ID)+"/scores", ""))
		if len(public["overall_scores"].([]any)) != 1 {
			t.Errorf("public = %v", public)
		}
	})
	t.Run("a site admin who IS a member sees it with a bearer token too", func(t *testing.T) {
		h.DB.AddMember(t, w.private.ID, w.siteAdmin.ID, testdb.RoleForecaster)
		bearer := opstest.BearerCaller(w.siteAdmin, ops.ScopeRead)
		if out := object(t, h.do(bearer, "GET", scores, "")); len(out["overall_scores"].([]any)) != 2 {
			t.Errorf("bearer member = %v", out)
		}
		object(t, h.do(bearer, "GET", breakdown, ""))
	})
}
