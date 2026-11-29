package rules

import "fmt"

// Scoring is not done in application code: v_forecasts.score is a SQL
// expression and the database is the authority. The functions here are the
// reference twins the tests pin to it, as lib/choice-forecast.ts was.
//
// Floating point. Each squared difference is written float64(d * d): the
// explicit conversion stops the Go compiler fusing the multiply into the
// following add (it may emit a fused multiply-add on arm64 and others), which
// would round differently from JavaScript's (o - p) ** 2 and Postgres's
// power(x, 2), both of which round the square before adding. d * d is used
// and not math.Pow(d, 2) because a product is correctly rounded.

// ScoreBinaryForecast is the Brier score of a yes/no forecast: (outcome - p)^2
// with outcome 1 for true and 0 for false. Lower is better.
func ScoreBinaryForecast(forecast float64, resolution bool) float64 {
	outcome := 0.0
	if resolution {
		outcome = 1
	}
	d := outcome - forecast
	return float64(d * d)
}

// ScoreChoiceForecast is the port of the TypeScript reference for a choice
// prop: the sum over the forecast's options of (outcome - p)^2, times
// ScoreWeight(kind, number of probabilities). Options are matched by id, not
// by position; a later outcome for the same id replaces an earlier one.
//
// It returns an error, "No outcome for option N" (the old wording, capital
// and all), where the old function threw: unlike the SQL, it refuses a forecast option with no outcome. Use
// ViewScore for what the view would actually return. With no probabilities
// at all an any_of score is NaN (0 times +Inf), as it was in JavaScript.
func ScoreChoiceForecast(kind PropKind, probabilities []OptionProbability, outcomes []OptionOutcome) (float64, error) {
	outcomeByID := make(map[int64]float64, len(outcomes))
	for _, o := range outcomes {
		v := 0.0
		if o.Outcome {
			v = 1
		}
		outcomeByID[o.OptionID] = v
	}
	sum := 0.0
	for _, p := range probabilities {
		outcome, ok := outcomeByID[p.OptionID]
		if !ok {
			return 0, fmt.Errorf("No outcome for option %d", p.OptionID)
		}
		d := outcome - p.Probability
		sum += float64(d * d)
	}
	return sum * ScoreWeight(kind, len(probabilities)), nil
}

// ViewScoreInput is one row of v_forecasts as the score expression sees it.
type ViewScoreInput struct {
	Kind PropKind
	// Settled is true when the prop has a resolutions row (resolution_id IS
	// NOT NULL), whether an answer or a void.
	Settled bool
	// Voided is resolutions.voided.
	Voided bool
	// Forecast is forecasts.forecast: set for a binary forecast, nil for a
	// choice forecast's header row.
	Forecast *float64
	// Resolution is resolutions.resolution: set only for an answered binary
	// prop.
	Resolution *bool
	// Probabilities are this forecast's forecast_options rows.
	Probabilities []OptionProbability
	// Outcomes are this resolution's resolution_options rows.
	Outcomes []OptionOutcome
}

// ViewScore mirrors the score column of v_forecasts, NULL included (nil):
//
//	CASE WHEN resolutions.voided THEN NULL ELSE CASE props.kind
//	  WHEN 'binary' THEN power(resolution::int - forecast, 2)
//	  ELSE (SELECT SUM(power(ro.outcome::int - fo.probability, 2))
//	               * CASE props.kind WHEN 'one_of' THEN 0.5
//	                 ELSE 1.0 / NULLIF(COUNT(*), 0) END
//	        FROM forecast_options fo JOIN resolution_options ro ON ...)
//	END END
//
// So: nil when the prop is unresolved or voided; (o - p)^2 for binary;
// 0.5 * sum for one_of; sum * (1 / k) for any_of. The sum runs over the inner
// join of the forecast's option rows with the resolution's on option id: an
// option missing from either side is left out, k is the number of joined rows
// and not the number of options on the prop, and no joined rows at all gives
// nil for both choice kinds (SUM of nothing is NULL; NULLIF keeps any_of from
// dividing by zero). As in the SQL, any kind that is not binary takes the
// option branch, and only one_of gets the 0.5.
//
// The any_of weight is multiplied in as 1/k, not divided out, because that is
// what the SQL and the TypeScript both do; the two can differ in the last
// bit. Postgres computes 1.0/k in numeric before converting to double; the
// test checks that agrees with the float division for every k up to
// MaxOptions. What cannot be reproduced is the order in which Postgres adds
// the rows, which is unspecified, so a score may differ from the database in
// the last bit; compare with a tolerance, as the old tests did.
func ViewScore(in ViewScoreInput) *float64 {
	if !in.Settled || in.Voided {
		return nil
	}
	if in.Kind == KindBinary {
		if in.Resolution == nil || in.Forecast == nil {
			return nil
		}
		score := ScoreBinaryForecast(*in.Forecast, *in.Resolution)
		return &score
	}

	outcomeByID := make(map[int64]float64, len(in.Outcomes))
	for _, o := range in.Outcomes {
		v := 0.0
		if o.Outcome {
			v = 1
		}
		outcomeByID[o.OptionID] = v
	}
	sum := 0.0
	joined := 0
	for _, p := range in.Probabilities {
		outcome, ok := outcomeByID[p.OptionID]
		if !ok {
			continue
		}
		d := outcome - p.Probability
		sum += float64(d * d)
		joined++
	}
	if joined == 0 {
		return nil
	}
	weight := 0.5
	if in.Kind != KindOneOf {
		weight = 1 / float64(joined)
	}
	score := sum * weight
	return &score
}
