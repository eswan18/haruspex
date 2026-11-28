package rules

import (
	"math"
	"math/big"
	"strconv"
	"testing"
)

// Ported from lib/choice-forecast.test.ts, describe("scoring"): the
// TypeScript reference functions.
func TestScoringReference(t *testing.T) {
	t.Run("binary is the plain Brier", func(t *testing.T) {
		if got := ScoreBinaryForecast(0.7, true); !closeTo(got, 0.09) {
			t.Errorf("0.7 true = %v, want 0.09", got)
		}
		if got := ScoreBinaryForecast(0.7, false); !closeTo(got, 0.49) {
			t.Errorf("0.7 false = %v, want 0.49", got)
		}
	})

	many := make([]OptionProbability, 10)
	manyOut := make([]OptionOutcome, 10)
	for i := range many {
		many[i] = OptionProbability{OptionID: int64(i + 1), Probability: 0.1}
		manyOut[i] = OptionOutcome{OptionID: int64(i + 1), Outcome: i == 0}
	}
	half := func(n int) []OptionProbability {
		out := make([]OptionProbability, n)
		for i := range out {
			out[i] = OptionProbability{OptionID: choiceIDs[i], Probability: 0.5}
		}
		return out
	}

	tests := []struct {
		name     string
		kind     PropKind
		probs    []OptionProbability
		outcomes []OptionOutcome
		want     float64
	}{
		{"one_of: uniform over 2/4/10 options scores 0.25 / 0.375 / 0.45 (2)", KindOneOf, uniform(2), oneHot(10, 2), 0.25},
		{"one_of: uniform over 2/4/10 options scores 0.25 / 0.375 / 0.45 (4)", KindOneOf, uniform(4), oneHot(10, 4), 0.375},
		{"one_of: uniform over 2/4/10 options scores 0.25 / 0.375 / 0.45 (10)", KindOneOf, many, manyOut, 0.45},
		{"one_of: a perfect forecast scores 0", KindOneOf, probsOf(0, 1, 0, 0), oneHot(20, 4), 0},
		{"one_of: all mass on a loser scores 1", KindOneOf, probsOf(0, 0, 1, 0), oneHot(20, 4), 1},
		{"one_of: two options reduces to the binary Brier", KindOneOf, probsOf(0.7, 0.3), oneHot(10, 2),
			ScoreBinaryForecast(0.7, true)},
		{"any_of: 50% on every option scores 0.25 regardless of count (2)", KindAnyOf, half(2), oneHot(10, 2), 0.25},
		{"any_of: 50% on every option scores 0.25 regardless of count (4)", KindAnyOf, half(4), oneHot(10, 4), 0.25},
		{"any_of: is the mean of per-option binary Briers", KindAnyOf, probsOf(0.9, 0.2), outcomesOf(true, true),
			(0.01 + 0.64) / 2},
		{"matches options by id, not by array order", KindOneOf,
			[]OptionProbability{{20, 1}, {10, 0}}, oneHot(20, 2), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ScoreChoiceForecast(tt.kind, tt.probs, tt.outcomes)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !closeTo(got, tt.want) {
				t.Errorf("ScoreChoiceForecast = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("refuses a forecast option with no outcome", func(t *testing.T) {
		_, err := ScoreChoiceForecast(KindOneOf, uniform(2), oneHot(10, 1))
		if err == nil || err.Error() != "No outcome for option 20" {
			t.Errorf("error = %v, want %q", err, "No outcome for option 20")
		}
	})

	t.Run("an any_of forecast with no options is NaN, as in JavaScript", func(t *testing.T) {
		got, err := ScoreChoiceForecast(KindAnyOf, nil, nil)
		if err != nil || !math.IsNaN(got) {
			t.Errorf("got %v, %v; want NaN, nil", got, err)
		}
	})
}

// The expected values below were worked by hand from the SQL definition of
// v_forecasts.score in docs/rewrite/inventory/database.md section 3.2; the
// arithmetic is written out beside each row.
func TestViewScoreBinary(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	yes, no := ptr(true), ptr(false)

	tests := []struct {
		name string
		in   ViewScoreInput
		want *float64
	}{
		{"0.7 yes: (1-0.7)^2", ViewScoreInput{Settled: true, Forecast: f(0.7), Resolution: yes}, f(0.09)},
		{"0.7 no: (0-0.7)^2", ViewScoreInput{Settled: true, Forecast: f(0.7), Resolution: no}, f(0.49)},
		{"0 yes: the worst", ViewScoreInput{Settled: true, Forecast: f(0), Resolution: yes}, f(1)},
		{"0 no: perfect", ViewScoreInput{Settled: true, Forecast: f(0), Resolution: no}, f(0)},
		{"1 yes: perfect", ViewScoreInput{Settled: true, Forecast: f(1), Resolution: yes}, f(0)},
		{"1 no: the worst", ViewScoreInput{Settled: true, Forecast: f(1), Resolution: no}, f(1)},
		{"0.5 yes", ViewScoreInput{Settled: true, Forecast: f(0.5), Resolution: yes}, f(0.25)},
		{"0.5 no", ViewScoreInput{Settled: true, Forecast: f(0.5), Resolution: no}, f(0.25)},
		{"0.25 yes: 0.75^2", ViewScoreInput{Settled: true, Forecast: f(0.25), Resolution: yes}, f(0.5625)},
		{"0.99 no: 0.99^2", ViewScoreInput{Settled: true, Forecast: f(0.99), Resolution: no}, f(0.9801)},
		{"0.1 yes: 0.9^2", ViewScoreInput{Settled: true, Forecast: f(0.1), Resolution: yes}, f(0.81)},
		{"0.33 no: 0.33^2", ViewScoreInput{Settled: true, Forecast: f(0.33), Resolution: no}, f(0.1089)},
		{"unresolved is NULL", ViewScoreInput{Forecast: f(0.7)}, nil},
		{"voided is NULL", ViewScoreInput{Settled: true, Voided: true, Forecast: f(0.7)}, nil},
		{"voided is NULL even if an answer were present", ViewScoreInput{Settled: true, Voided: true, Forecast: f(0.7), Resolution: yes}, nil},
		{"a NULL forecast is NULL", ViewScoreInput{Settled: true, Resolution: yes}, nil},
		{"a NULL resolution on a settled row is NULL", ViewScoreInput{Settled: true, Forecast: f(0.7)}, nil},
		{"option rows are ignored for a binary prop", ViewScoreInput{Settled: true, Forecast: f(0.7), Resolution: yes,
			Probabilities: probsOf(1, 0), Outcomes: outcomesOf(false, true)}, f(0.09)},
	}
	runViewScore(t, KindBinary, tests)
}

func TestViewScoreOneOf(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	many := make([]OptionProbability, 10)
	manyOut := make([]OptionOutcome, 10)
	for i := range many {
		many[i] = OptionProbability{OptionID: int64(i + 1), Probability: 0.1}
		manyOut[i] = OptionOutcome{OptionID: int64(i + 1), Outcome: i == 0}
	}
	settled := func(p []OptionProbability, o []OptionOutcome) ViewScoreInput {
		return ViewScoreInput{Settled: true, Probabilities: p, Outcomes: o}
	}

	tests := []struct {
		name string
		in   ViewScoreInput
		want *float64
	}{
		{"uniform over 2, one winner: 0.5*(0.25+0.25)", settled(uniform(2), oneHot(10, 2)), f(0.25)},
		{"uniform over 4: 0.5*(0.5625+3*0.0625)", settled(uniform(4), oneHot(10, 4)), f(0.375)},
		{"uniform over 10: 0.5*(0.81+9*0.01)", settled(many, manyOut), f(0.45)},
		{"perfect: 0", settled(probsOf(0, 1, 0, 0), oneHot(20, 4)), f(0)},
		{"all mass on a loser: 0.5*(1+1)", settled(probsOf(0, 0, 1, 0), oneHot(20, 4)), f(1)},
		{"(0.7, 0.3), first wins: 0.5*(0.09+0.09), the binary score", settled(probsOf(0.7, 0.3), oneHot(10, 2)), f(0.09)},
		{"(0.7, 0.3), second wins: 0.5*(0.49+0.49)", settled(probsOf(0.7, 0.3), oneHot(20, 2)), f(0.49)},
		{"(0.5, 0.3, 0.2), third wins: 0.5*(0.25+0.09+0.64)", settled(probsOf(0.5, 0.3, 0.2), oneHot(30, 3)), f(0.49)},
		{"(0.5, 0.3, 0.2), first wins: 0.5*(0.25+0.09+0.04)", settled(probsOf(0.5, 0.3, 0.2), oneHot(10, 3)), f(0.19)},
		{"probabilities at 0 and 1 on the wrong sides: 0.5*(1+1)", settled(probsOf(0, 1), oneHot(10, 2)), f(1)},
		{"a single option at 1 that wins: 0", settled(probsOf(1), oneHot(10, 1)), f(0)},
		{"a single option at 0.4 that wins: 0.5*0.36", settled(probsOf(0.4), oneHot(10, 1)), f(0.18)},
		{"matched by id, not by order", settled([]OptionProbability{{20, 1}, {10, 0}}, oneHot(20, 2)), f(0)},
		{"no winner at all (the SQL still scores it): 0.5*(0.25+0.25)", settled(probsOf(0.5, 0.5), outcomesOf(false, false)), f(0.25)},
		{"only one option joins: 0.5*(1-0.6)^2", settled(probsOf(0.6, 0.4), oneHot(10, 1)), f(0.08)},
		{"no matching option rows is NULL", settled(probsOf(0.6, 0.4), []OptionOutcome{{98, true}, {99, false}}), nil},
		{"no forecast option rows is NULL", settled(nil, oneHot(10, 2)), nil},
		{"no outcome rows is NULL", settled(probsOf(0.6, 0.4), nil), nil},
		{"unresolved is NULL", ViewScoreInput{Probabilities: probsOf(0.6, 0.4)}, nil},
		{"unresolved is NULL even if outcome rows were passed", ViewScoreInput{Probabilities: probsOf(0.6, 0.4), Outcomes: oneHot(10, 2)}, nil},
		{"voided is NULL", ViewScoreInput{Settled: true, Voided: true, Probabilities: probsOf(0.6, 0.4)}, nil},
		{"voided is NULL even if outcome rows were passed", ViewScoreInput{Settled: true, Voided: true, Probabilities: probsOf(0.6, 0.4), Outcomes: oneHot(10, 2)}, nil},
	}
	runViewScore(t, KindOneOf, tests)
}

func TestViewScoreAnyOf(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	settled := func(p []OptionProbability, o []OptionOutcome) ViewScoreInput {
		return ViewScoreInput{Settled: true, Probabilities: p, Outcomes: o}
	}

	tests := []struct {
		name string
		in   ViewScoreInput
		want *float64
	}{
		{"0.5 on 2 options: (0.25+0.25)/2", settled(probsOf(0.5, 0.5), oneHot(10, 2)), f(0.25)},
		{"0.5 on 4 options: 4*0.25/4", settled(allProbs(0.5), oneHot(10, 4)), f(0.25)},
		{"(0.9, 0.2), both true: (0.01+0.64)/2", settled(probsOf(0.9, 0.2), outcomesOf(true, true)), f(0.325)},
		{"(0.9, 0.2), none true: (0.81+0.04)/2", settled(probsOf(0.9, 0.2), outcomesOf(false, false)), f(0.425)},
		{"perfect over three: 0", settled(probsOf(1, 0, 1), outcomesOf(true, false, true)), f(0)},
		{"worst over two: (1+1)/2", settled(probsOf(0, 1), outcomesOf(true, false)), f(1)},
		{"all at 1 and all true over four: 0", settled(allProbs(1), outcomesOf(true, true, true, true)), f(0)},
		{"a single option, 0.3 and true: 0.49/1", settled(probsOf(0.3), outcomesOf(true)), f(0.49)},
		{"a single option, 0 and false: 0", settled(probsOf(0), outcomesOf(false)), f(0)},
		{"a single option, 1 and false: 1", settled(probsOf(1), outcomesOf(false)), f(1)},
		{"(0.8, 0.6, 0.1) with (T, F, F): (0.04+0.36+0.01)/3", settled(probsOf(0.8, 0.6, 0.1), outcomesOf(true, false, false)), f(0.41 / 3)},
		{"(0.25, 0.75), both true: (0.5625+0.0625)/2", settled(probsOf(0.25, 0.75), outcomesOf(true, true)), f(0.3125)},
		{"matched by id, not by order", settled([]OptionProbability{{20, 0.2}, {10, 0.9}}, outcomesOf(true, true)), f(0.325)},
		{"the divisor is the joined rows, not the prop's options: (0.04+0.36)/2",
			settled(probsOf(0.8, 0.6, 0.1), outcomesOf(true, false)), f(0.2)},
		{"an outcome with no forecast row is left out too: (0.04)/1",
			settled(probsOf(0.8), outcomesOf(true, false, false)), f(0.04)},
		{"no matching option rows is NULL, not a division by zero", settled(probsOf(0.8, 0.6), []OptionOutcome{{98, true}}), nil},
		{"no forecast option rows is NULL", settled(nil, outcomesOf(true, false)), nil},
		{"no outcome rows is NULL", settled(probsOf(0.8, 0.6), nil), nil},
		{"unresolved is NULL", ViewScoreInput{Probabilities: probsOf(0.8, 0.6)}, nil},
		{"voided is NULL", ViewScoreInput{Settled: true, Voided: true, Probabilities: probsOf(0.8, 0.6)}, nil},
		{"voided is NULL even if outcome rows were passed", ViewScoreInput{Settled: true, Voided: true, Probabilities: probsOf(0.8, 0.6), Outcomes: outcomesOf(true, true)}, nil},
	}
	runViewScore(t, KindAnyOf, tests)
}

func runViewScore(t *testing.T, kind PropKind, tests []struct {
	name string
	in   ViewScoreInput
	want *float64
}) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Kind = kind
			got := ViewScore(tt.in)
			switch {
			case tt.want == nil && got != nil:
				t.Errorf("ViewScore = %v, want NULL", *got)
			case tt.want != nil && got == nil:
				t.Errorf("ViewScore = NULL, want %v", *tt.want)
			case tt.want != nil && !closeTo(*got, *tt.want):
				t.Errorf("ViewScore = %v, want %v", *got, *tt.want)
			}
		})
	}
}

// Where every option is covered, the view's score and the TypeScript
// reference are the same number; the old integration test pinned exactly
// that.
func TestViewScoreAgreesWithReference(t *testing.T) {
	for _, kind := range []PropKind{KindOneOf, KindAnyOf} {
		probs := probsOf(0.23, 0.18, 0.15, 0.44)
		outcomes := oneHot(30, 4)
		ref, err := ScoreChoiceForecast(kind, probs, outcomes)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		got := ViewScore(ViewScoreInput{Kind: kind, Settled: true, Probabilities: probs, Outcomes: outcomes})
		if got == nil || *got != ref {
			t.Errorf("%s: ViewScore = %v, reference = %v", kind, got, ref)
		}
	}
}

// Postgres computes the any_of weight as numeric 1.0 / k and only then
// converts to double precision. Twenty decimal places is the scale Postgres
// is understood to give that division (not checked against a database here);
// for every k an any_of prop can have, that decimal converts to the same
// double as the float division used in ViewScore.
func TestAnyOfWeightMatchesNumericDivision(t *testing.T) {
	for k := 1; k <= MaxOptions; k++ {
		decimal := new(big.Rat).SetFrac64(1, int64(k)).FloatString(20)
		viaNumeric, err := strconv.ParseFloat(decimal, 64)
		if err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
		if direct := 1 / float64(k); viaNumeric != direct {
			t.Errorf("k=%d: numeric %s converts to %v, float division gives %v", k, decimal, viaNumeric, direct)
		}
	}
}
