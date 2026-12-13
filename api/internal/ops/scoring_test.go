package ops_test

import (
	"math"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Scores are never computed in Go: every score the API returns is
// v_forecasts.score. These tests pin that column, as the API returns it, to
// rules' reference functions, as tests/integration/choice-props-scoring did
// with lib/choice-forecast.ts.

// fcScoreOf is the score the API returns for one user's forecast on a prop,
// read as that user, who alone sees it while the prop is open.
func fcScoreOf(t *testing.T, svc *ops.Service, userID, propID int64) *float64 {
	t.Helper()
	list, err := svc.ListForecasts(ctx, caller(testdb.User{ID: userID}), ops.ForecastFilter{UserID: &userID, PropID: &propID})
	wantOK(t, err)
	if len(list) != 1 {
		t.Fatalf("%d forecast rows for user %d on prop %d, want 1", len(list), userID, propID)
	}
	return list[0].Score
}

func fcRuleProbs(options []testdb.PropOption, ps ...float64) []rules.OptionProbability {
	out := make([]rules.OptionProbability, len(ps))
	for i, p := range ps {
		out[i] = rules.OptionProbability{OptionID: options[i].ID, Probability: p}
	}
	return out
}

func fcRuleOutcomes(options []testdb.PropOption, outcomes ...bool) []rules.OptionOutcome {
	out := make([]rules.OptionOutcome, len(outcomes))
	for i, o := range outcomes {
		out[i] = rules.OptionOutcome{OptionID: options[i].ID, Outcome: o}
	}
	return out
}

// tests/integration/choice-props-scoring.integration.test.ts.
func TestScoreForEveryPropKind(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-10 }

	t.Run("binary is unchanged: (outcome - p)^2", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop := d.CreateProp(t, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, prop.ID, 0.7)
		if got := fcScoreOf(t, svc, user.ID, prop.ID); got != nil {
			t.Fatalf("score before resolution = %v, want null", *got)
		}
		d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
		expected := rules.ScoreBinaryForecast(0.7, true)
		if got := fcScoreOf(t, svc, user.ID, prop.ID); !near(got, expected) {
			t.Errorf("score = %v, want %v", got, expected)
		}
		// Sanity: (1 - 0.7)^2
		if math.Abs(expected-0.09) > 1e-10 {
			t.Errorf("reference = %v, want 0.09", expected)
		}
	})

	t.Run("one_of matches scoreChoiceForecast and halves the multi-category Brier", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"Knicks", "Spurs", "Thunder", "Other"}, testdb.PropOpts{})
		d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.23, 0.18, 0.15, 0.44))
		if got := fcScoreOf(t, svc, user.ID, prop.ID); got != nil {
			t.Fatalf("score before resolution = %v, want null", *got)
		}
		d.CreateChoiceResolution(t, prop.ID, fcOutcomes(options, false, true, false, false), testdb.ResolutionOpts{})
		expected, err := rules.ScoreChoiceForecast(rules.KindOneOf,
			fcRuleProbs(options, 0.23, 0.18, 0.15, 0.44), fcRuleOutcomes(options, false, true, false, false))
		wantOK(t, err)
		if got := fcScoreOf(t, svc, user.ID, prop.ID); !near(got, expected) {
			t.Errorf("score = %v, want %v", got, expected)
		}
		// Sanity: 1/2 * [(0.23)^2 + (1 - 0.18)^2 + (0.15)^2 + (0.44)^2]
		if math.Abs(expected-0.5*(0.0529+0.6724+0.0225+0.1936)) > 1e-10 {
			t.Errorf("reference = %v", expected)
		}
	})

	t.Run("any_of matches scoreChoiceForecast and averages per-option Briers", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B", "C"}, testdb.PropOpts{})
		d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.9, 0.2, 0.5))
		if got := fcScoreOf(t, svc, user.ID, prop.ID); got != nil {
			t.Fatalf("score before resolution = %v, want null", *got)
		}
		d.CreateChoiceResolution(t, prop.ID, fcOutcomes(options, true, true, false), testdb.ResolutionOpts{})
		expected, err := rules.ScoreChoiceForecast(rules.KindAnyOf,
			fcRuleProbs(options, 0.9, 0.2, 0.5), fcRuleOutcomes(options, true, true, false))
		wantOK(t, err)
		if got := fcScoreOf(t, svc, user.ID, prop.ID); !near(got, expected) {
			t.Errorf("score = %v, want %v", got, expected)
		}
		// Sanity: 1/3 * [(1 - 0.9)^2 + (1 - 0.2)^2 + (0.5)^2]
		if math.Abs(expected-(0.01+0.64+0.25)/3) > 1e-10 {
			t.Errorf("reference = %v", expected)
		}
	})

	t.Run("a competition average counts a choice prop once", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		binary := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, binary.ID, 0.6)
		d.CreateResolution(t, binary.ID, false, testdb.ResolutionOpts{})
		prop, options := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B", "C", "D"}, testdb.PropOpts{CompetitionID: &competition.ID})
		d.CreateChoiceForecast(t, user.ID, prop.ID, fcSeedProbs(options, 0.25, 0.25, 0.25, 0.25))
		d.CreateChoiceResolution(t, prop.ID, fcOutcomes(options, true, false, false, false), testdb.ResolutionOpts{})

		// One row per (user, prop) regardless of kind: the four-option prop
		// must not weigh four times as much as the binary one in an average.
		rows, err := svc.ListForecasts(ctx, caller(user), ops.ForecastFilter{UserID: &user.ID, Competition: testdb.Ptr(ops.ID(competition.ID))})
		wantOK(t, err)
		if len(rows) != 2 {
			t.Fatalf("%d rows, want 2", len(rows))
		}
		scores := map[int64]*float64{}
		for _, r := range rows {
			scores[r.PropID] = r.Score
		}
		if !near(scores[binary.ID], 0.36) {
			t.Errorf("binary score = %v, want 0.36", scores[binary.ID])
		}
		// 1/2 * [(1 - 0.25)^2 + 3 * (0.25)^2]
		if !near(scores[prop.ID], 0.5*(0.5625+3*0.0625)) {
			t.Errorf("choice score = %v, want 0.375", scores[prop.ID])
		}
	})
}

// tests/integration/voided-props-schema.integration.test.ts, the two cases
// that are about what the views return.
func TestScoreOfAVoidedProp(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("exposes resolution_voided through v_props and v_forecasts", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		open := d.CreateProp(t, testdb.PropOpts{})
		answered := d.CreateProp(t, testdb.PropOpts{})
		voided := d.CreateProp(t, testdb.PropOpts{})
		for _, p := range []testdb.Prop{open, answered, voided} {
			d.CreateForecast(t, user.ID, p.ID, 0.5)
		}
		d.CreateResolution(t, answered.ID, true, testdb.ResolutionOpts{})
		d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})

		want := map[int64]*bool{open.ID: nil, answered.ID: testdb.Ptr(false), voided.ID: testdb.Ptr(true)}
		forecasts, err := svc.ListForecasts(ctx, caller(user), ops.ForecastFilter{UserID: &user.ID})
		wantOK(t, err)
		if len(forecasts) != 3 {
			t.Fatalf("%d forecasts", len(forecasts))
		}
		for _, f := range forecasts {
			w := want[f.PropID]
			if (f.ResolutionVoided == nil) != (w == nil) || (w != nil && *f.ResolutionVoided != *w) {
				t.Errorf("v_forecasts resolution_voided for prop %d = %v, want %v", f.PropID, f.ResolutionVoided, w)
			}
			// resolution_id still says "settled" for a void.
			if (f.ResolutionID != nil) != (w != nil) {
				t.Errorf("resolution_id for prop %d = %v", f.PropID, f.ResolutionID)
			}
		}
		for propID, w := range want {
			p, err := svc.GetProp(ctx, caller(user), propID)
			wantOK(t, err)
			if (p.ResolutionVoided == nil) != (w == nil) || (w != nil && *p.ResolutionVoided != *w) {
				t.Errorf("v_props resolution_voided for prop %d = %v, want %v", propID, p.ResolutionVoided, w)
			}
		}
	})

	t.Run("scores a voided prop as null for every kind", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		binary := d.CreateProp(t, testdb.PropOpts{})
		oneOf, oneOfOptions := d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"}, testdb.PropOpts{})
		anyOf, anyOfOptions := d.CreateChoiceProp(t, testdb.KindAnyOf, []string{"A", "B"}, testdb.PropOpts{})
		d.CreateForecast(t, user.ID, binary.ID, 0.7)
		d.CreateChoiceForecast(t, user.ID, oneOf.ID, fcSeedProbs(oneOfOptions, 0.6, 0.4))
		d.CreateChoiceForecast(t, user.ID, anyOf.ID, fcSeedProbs(anyOfOptions, 0.6, 0.4))
		for _, p := range []testdb.Prop{binary, oneOf, anyOf} {
			d.CreateVoidResolution(t, p.ID, testdb.ResolutionOpts{})
			if got := fcScoreOf(t, svc, user.ID, p.ID); got != nil {
				t.Errorf("%s: score of a voided prop = %v, want null", p.Kind, *got)
			}
		}
	})
}

// fcRawScoreInput reads, through the owner, everything the view's score
// expression reads for one forecast.
func fcRawScoreInput(t *testing.T, d *testdb.DB, forecastID int64) rules.ViewScoreInput {
	t.Helper()
	var in rules.ViewScoreInput
	var kind string
	var resolutionID *int64
	var voided *bool
	err := d.Owner.QueryRow(ctx,
		`SELECT p.kind, f.forecast::float8, r.id, r.resolution, r.voided
		 FROM forecasts f JOIN props p ON p.id = f.prop_id LEFT JOIN resolutions r ON r.prop_id = p.id
		 WHERE f.id = $1`, forecastID).Scan(&kind, &in.Forecast, &resolutionID, &in.Resolution, &voided)
	if err != nil {
		t.Fatal(err)
	}
	in.Kind = rules.PropKind(kind)
	in.Settled = resolutionID != nil
	in.Voided = voided != nil && *voided
	rows, err := d.Owner.Query(ctx, `SELECT option_id, probability FROM forecast_options WHERE forecast_id = $1 ORDER BY option_id`, forecastID)
	if err != nil {
		t.Fatal(err)
	}
	if in.Probabilities, err = pgx.CollectRows(rows, pgx.RowToStructByPos[rules.OptionProbability]); err != nil {
		t.Fatal(err)
	}
	if resolutionID != nil {
		rows, err := d.Owner.Query(ctx, `SELECT option_id, outcome FROM resolution_options WHERE resolution_id = $1 ORDER BY option_id`, *resolutionID)
		if err != nil {
			t.Fatal(err)
		}
		if in.Outcomes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[rules.OptionOutcome]); err != nil {
			t.Fatal(err)
		}
	}
	return in
}

// The cross-check: for binary, one_of and any_of props in every state, with
// several forecasters each, the score the API returns equals
// rules.ViewScore computed from the raw tables.
func TestScoresMatchRulesViewScore(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	users := []testdb.User{d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})}

	// Probabilities with no short binary representation, differing per user.
	spread := func(u, n int) []float64 {
		out := make([]float64, n)
		for i := range out {
			out[i] = math.Mod(0.137*float64(u+1)+0.291*float64(i+1), 1)
		}
		return out
	}
	labels := []string{"A", "B", "C", "D", "E"}
	// wantNull records, per prop, whether every score must be null; the
	// cross-check alone would pass if both sides were always null.
	wantNull := map[int64]bool{}
	scored, null := 0, 0

	binary := func(name string) testdb.Prop {
		p := d.CreateProp(t, testdb.PropOpts{Text: uniqueName(name)})
		for u, user := range users {
			d.CreateForecast(t, user.ID, p.ID, spread(u, 1)[0])
		}
		return p
	}
	choice := func(name, kind string, n int) (testdb.Prop, []testdb.PropOption) {
		p, options := d.CreateChoiceProp(t, kind, labels[:n], testdb.PropOpts{Text: uniqueName(name)})
		for u, user := range users {
			d.CreateChoiceForecast(t, user.ID, p.ID, fcSeedProbs(options, spread(u, n)...))
		}
		return p, options
	}
	resolveChoice := func(p testdb.Prop, options []testdb.PropOption, outcomes ...bool) {
		t.Helper()
		in := make([]ops.OptionOutcome, len(outcomes))
		for i, o := range outcomes {
			in[i] = ops.OptionOutcome{OptionID: options[i].ID, Outcome: o}
		}
		wantOK(t, svc.ResolveProp(ctx, caller(admin), p.ID, ops.ResolveRequest{Outcomes: in, Overwrite: true}))
	}
	void := func(p testdb.Prop) {
		t.Helper()
		wantOK(t, svc.ResolveProp(ctx, caller(admin), p.ID, ops.ResolveRequest{Voided: ops.Void, Overwrite: true}))
	}
	yesNo := func(p testdb.Prop, answer bool) {
		t.Helper()
		wantOK(t, svc.ResolveProp(ctx, caller(admin), p.ID, ops.ResolveRequest{Resolution: &answer, Overwrite: true}))
	}

	// Binary: unresolved, yes, no, voided, and answered-voided-answered.
	wantNull[binary("binary unresolved").ID] = true
	yesNo(binary("binary yes"), true)
	yesNo(binary("binary no"), false)
	p := binary("binary voided")
	void(p)
	wantNull[p.ID] = true
	p = binary("binary resolved, voided, unvoided")
	yesNo(p, true)
	void(p)
	yesNo(p, false)

	// Choice props with 2, 3 and 5 options, each kind.
	for _, n := range []int{2, 3, 5} {
		winner := make([]bool, n)
		winner[n-1] = true
		mixed := make([]bool, n)
		for i := range mixed {
			mixed[i] = i%2 == 0
		}
		none := make([]bool, n)
		every := make([]bool, n)
		for i := range every {
			every[i] = true
		}

		p, _ := choice("one_of unresolved", testdb.KindOneOf, n)
		wantNull[p.ID] = true
		p, o := choice("one_of resolved", testdb.KindOneOf, n)
		resolveChoice(p, o, winner...)
		p, o = choice("one_of voided", testdb.KindOneOf, n)
		void(p)
		wantNull[p.ID] = true
		p, o = choice("one_of resolved, voided, unvoided", testdb.KindOneOf, n)
		resolveChoice(p, o, winner...)
		void(p)
		first := make([]bool, n)
		first[0] = true
		resolveChoice(p, o, first...)

		p, _ = choice("any_of unresolved", testdb.KindAnyOf, n)
		wantNull[p.ID] = true
		p, o = choice("any_of mixed", testdb.KindAnyOf, n)
		resolveChoice(p, o, mixed...)
		p, o = choice("any_of with every option false", testdb.KindAnyOf, n)
		resolveChoice(p, o, none...)
		p, o = choice("any_of with every option true", testdb.KindAnyOf, n)
		resolveChoice(p, o, every...)
		p, o = choice("any_of voided", testdb.KindAnyOf, n)
		resolveChoice(p, o, mixed...)
		void(p)
		wantNull[p.ID] = true
		p, o = choice("any_of resolved, voided, unvoided", testdb.KindAnyOf, n)
		resolveChoice(p, o, mixed...)
		void(p)
		resolveChoice(p, o, none...)
	}

	// Partial coverage, which no operation can produce (the validators insist
	// on every option) but the schema allows; seeded through the owner. The
	// view sums over the INNER JOIN of the forecast's rows with the
	// resolution's, and any_of divides by the number of joined rows.
	for _, kind := range []string{testdb.KindOneOf, testdb.KindAnyOf} {
		// A forecast missing two of five options, fully resolved.
		p, o := d.CreateChoiceProp(t, kind, labels, testdb.PropOpts{Text: uniqueName(kind + " partial forecast")})
		d.CreateChoiceForecast(t, users[0].ID, p.ID, fcSeedProbs(o[:3], 0.31, 0.47, 0.22))
		d.CreateChoiceForecast(t, users[1].ID, p.ID, fcSeedProbs(o, spread(1, 5)...))
		d.CreateChoiceResolution(t, p.ID, fcOutcomes(o, false, true, false, false, false), testdb.ResolutionOpts{})

		// A resolution missing two of five options, fully forecast; and a
		// forecast and a resolution that overlap in one option only.
		p, o = d.CreateChoiceProp(t, kind, labels, testdb.PropOpts{Text: uniqueName(kind + " partial resolution")})
		d.CreateChoiceForecast(t, users[0].ID, p.ID, fcSeedProbs(o, spread(0, 5)...))
		d.CreateChoiceForecast(t, users[1].ID, p.ID, fcSeedProbs(o[:1], 0.83))
		d.CreateChoiceResolution(t, p.ID, []testdb.OptionOutcome{
			{OptionID: o[0].ID, Outcome: true}, {OptionID: o[3].ID, Outcome: false}, {OptionID: o[4].ID, Outcome: true},
		}, testdb.ResolutionOpts{})

		// No overlap at all: a header with no option rows, and a forecast
		// whose options the resolution does not mention. SUM over nothing is
		// NULL, for both kinds.
		p, o = d.CreateChoiceProp(t, kind, labels, testdb.PropOpts{Text: uniqueName(kind + " no overlap")})
		d.CreateChoiceForecast(t, users[0].ID, p.ID, nil)
		d.CreateChoiceForecast(t, users[1].ID, p.ID, fcSeedProbs(o[:2], 0.5, 0.5))
		d.CreateChoiceResolution(t, p.ID, []testdb.OptionOutcome{{OptionID: o[4].ID, Outcome: true}}, testdb.ResolutionOpts{})
		wantNull[p.ID] = true
	}

	list, err := svc.ListForecasts(ctx, caller(admin), ops.ForecastFilter{})
	wantOK(t, err)
	if len(list) < 100 {
		t.Fatalf("only %d forecast rows; the fixture is broken", len(list))
	}
	for _, f := range list {
		in := fcRawScoreInput(t, d, f.ForecastID)
		want := rules.ViewScore(in)
		label := string(f.PropKind) + " prop " + itoa(f.PropID) + " (" + f.PropText + "), forecast " + itoa(f.ForecastID)
		switch {
		case want == nil && f.Score == nil:
			null++
		case want == nil || f.Score == nil:
			t.Errorf("%s: API score %v, rules.ViewScore %v", label, fcShow(f.Score), fcShow(want))
		case math.Abs(*want-*f.Score) > 1e-12:
			t.Errorf("%s: API score %v, rules.ViewScore %v", label, *f.Score, *want)
		default:
			scored++
			// Not "at most 1": the seeded one_of probabilities need not
			// sum to 1, which only the application enforces.
			if *f.Score < 0 {
				t.Errorf("%s: score %v is negative", label, *f.Score)
			}
		}
		if wantNull[f.PropID] != (f.Score == nil) {
			t.Errorf("%s: score %v, want null = %v", label, fcShow(f.Score), wantNull[f.PropID])
		}
	}
	if scored < 60 || null < 30 {
		t.Errorf("%d scored and %d null rows: the fixture no longer covers both", scored, null)
	}
}

func fcShow(v *float64) any {
	if v == nil {
		return "null"
	}
	return *v
}
