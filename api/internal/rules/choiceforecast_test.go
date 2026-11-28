package rules

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

var choiceIDs = []int64{10, 20, 30, 40}

func uniform(n int) []OptionProbability {
	out := make([]OptionProbability, n)
	for i := 0; i < n; i++ {
		out[i] = OptionProbability{OptionID: choiceIDs[i], Probability: 1 / float64(n)}
	}
	return out
}

func oneHot(winner int64, n int) []OptionOutcome {
	out := make([]OptionOutcome, n)
	for i := 0; i < n; i++ {
		out[i] = OptionOutcome{OptionID: choiceIDs[i], Outcome: choiceIDs[i] == winner}
	}
	return out
}

func probsOf(values ...float64) []OptionProbability {
	out := make([]OptionProbability, len(values))
	for i, v := range values {
		out[i] = OptionProbability{OptionID: choiceIDs[i], Probability: v}
	}
	return out
}

func outcomesOf(values ...bool) []OptionOutcome {
	out := make([]OptionOutcome, len(values))
	for i, v := range values {
		out[i] = OptionOutcome{OptionID: choiceIDs[i], Outcome: v}
	}
	return out
}

func allProbs(v float64) []OptionProbability { return probsOf(v, v, v, v) }

// Ported from lib/choice-forecast.test.ts, describe("validateOptionLabels").
// The old cases only asserted "some error"; these also pin the exact
// messages, which are part of the contract.
func TestValidateOptionLabels(t *testing.T) {
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("Option %d", i)
	}
	emoji := string(rune(0x1F600))
	tests := []struct {
		name   string
		labels []string
		want   []string
	}{
		{"accepts 2..20 trimmed unique non-empty labels", []string{"Knicks", " Spurs "}, []string{}},
		{"rejects fewer than 2", []string{"Only"}, []string{"At least 2 options are required"}},
		{"rejects more than 20", many, []string{"At most 20 options are allowed"}},
		{"rejects blank labels", []string{"A", "   "}, []string{"Options cannot be blank"}},
		{"rejects duplicates after trimming", []string{"A", "A "}, []string{"Options must be unique"}},
		{"rejects labels over 200 characters", []string{"A", strings.Repeat("x", 201)},
			[]string{"Options must be at most 200 characters"}},
		// Not in the old suite.
		{"accepts a label of exactly 200 characters", []string{"A", strings.Repeat("x", 200)}, []string{}},
		{"accepts exactly 20 labels", many[:20], []string{}},
		{"is case-sensitive about duplicates", []string{"a", "A"}, []string{}},
		{"counts UTF-16 units, so 101 emoji are too long", []string{"A", strings.Repeat(emoji, 101)},
			[]string{"Options must be at most 200 characters"}},
		{"counts UTF-16 units, so 100 emoji fit", []string{"A", strings.Repeat(emoji, 100)}, []string{}},
		{"returns every message that applies, in order", []string{""},
			[]string{"At least 2 options are required", "Options cannot be blank"}},
		{"reports blank, long and duplicate together", []string{" ", "", strings.Repeat("x", 201)},
			[]string{"Options cannot be blank", "Options must be at most 200 characters", "Options must be unique"}},
		{"rejects no labels at all", nil, []string{"At least 2 options are required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidateOptionLabels(tt.labels); !sameStrings(got, tt.want) {
				t.Errorf("ValidateOptionLabels = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidatePropOptions(t *testing.T) {
	tests := []struct {
		name        string
		kind        PropKind
		options     []string
		wantTrimmed []string
		wantErrs    []string
	}{
		{"a yes/no prop with no options is fine", KindBinary, nil, []string{}, []string{}},
		{"a yes/no prop may not have options", KindBinary, []string{"A"}, []string{"A"},
			[]string{"Yes/no propositions do not have options"}},
		{"a yes/no prop may not have even a blank option", KindBinary, []string{"  "}, []string{""},
			[]string{"Yes/no propositions do not have options"}},
		{"a choice prop's options are trimmed and checked", KindOneOf, []string{" A ", "B"}, []string{"A", "B"}, []string{}},
		{"a choice prop needs options", KindAnyOf, nil, []string{}, []string{"At least 2 options are required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			trimmed, errs := ValidatePropOptions(tt.kind, tt.options)
			if !sameStrings(trimmed, tt.wantTrimmed) {
				t.Errorf("trimmed = %q, want %q", trimmed, tt.wantTrimmed)
			}
			if !sameStrings(errs, tt.wantErrs) {
				t.Errorf("errs = %q, want %q", errs, tt.wantErrs)
			}
		})
	}
}

// Ported from describe("validateChoiceForecast").
func TestValidateChoiceForecast(t *testing.T) {
	tests := []struct {
		name  string
		kind  PropKind
		probs []OptionProbability
		want  []string
	}{
		{"accepts a one_of forecast that covers every option and sums to 1", KindOneOf, uniform(4), []string{}},
		{"tolerates floating-point drift in the sum", KindOneOf, probsOf(0.23, 0.18, 0.15, 0.44), []string{}},
		{"rejects a one_of forecast that does not sum to 1", KindOneOf, allProbs(0.5),
			[]string{"Probabilities for a pick-one prop must sum to 100%"}},
		{"accepts an any_of forecast with any sum", KindAnyOf, allProbs(0.9), []string{}},
		{"rejects a missing option", KindAnyOf, uniform(3), []string{"Missing probability for option 40"}},
		{"rejects an unknown option", KindAnyOf, append(uniform(4), OptionProbability{OptionID: 999, Probability: 0}),
			[]string{"Unknown option 999"}},
		{"rejects a duplicated option", KindAnyOf, append(uniform(4), OptionProbability{OptionID: 10, Probability: 0}),
			[]string{"Option 10 appears more than once"}},
		{"rejects probabilities outside [0, 1] or non-finite (1.2)", KindAnyOf, allProbs(1.2),
			[]string{"Probabilities must be between 0 and 1"}},
		{"rejects probabilities outside [0, 1] or non-finite (NaN)", KindAnyOf, allProbs(math.NaN()),
			[]string{"Probabilities must be between 0 and 1"}},
		// Not in the old suite: the inventory's remaining vectors and the
		// ordering of messages.
		{"rejects a negative probability", KindAnyOf, probsOf(-0.1, 0.5, 0.5, 0.5),
			[]string{"Probabilities must be between 0 and 1"}},
		{"rejects 1.1", KindAnyOf, probsOf(0.5, 1.1, 0.5, 0.5), []string{"Probabilities must be between 0 and 1"}},
		{"rejects Infinity", KindAnyOf, probsOf(0.5, 0.5, math.Inf(1), 0.5),
			[]string{"Probabilities must be between 0 and 1"}},
		{"says the range message once however many are out of range", KindOneOf, allProbs(-1),
			[]string{"Probabilities must be between 0 and 1"}},
		{"accepts probabilities at exactly 0 and 1", KindOneOf, probsOf(0, 1, 0, 0), []string{}},
		{"rejects a one_of sum of 0.9", KindOneOf, probsOf(0.3, 0.3, 0.2, 0.1),
			[]string{"Probabilities for a pick-one prop must sum to 100%"}},
		{"accepts a one_of sum inside the tolerance", KindOneOf, probsOf(0.25, 0.25, 0.25, 0.2500005), []string{}},
		{"rejects a one_of sum outside the tolerance", KindOneOf, probsOf(0.25, 0.25, 0.25, 0.250002),
			[]string{"Probabilities for a pick-one prop must sum to 100%"}},
		{"skips the sum rule when coverage already failed", KindOneOf, uniform(3),
			[]string{"Missing probability for option 40"}},
		{"reports unknown, then repeated, then missing, then range", KindOneOf,
			[]OptionProbability{{999, 0.5}, {10, 0.5}, {10, 2}, {999, 0}},
			[]string{
				"Unknown option 999",
				"Option 10 appears more than once",
				"Unknown option 999",
				"Option 999 appears more than once",
				"Missing probability for option 20",
				"Missing probability for option 30",
				"Missing probability for option 40",
				"Probabilities must be between 0 and 1",
			}},
		{"rejects an empty forecast, naming every option", KindAnyOf, nil,
			[]string{
				"Missing probability for option 10",
				"Missing probability for option 20",
				"Missing probability for option 30",
				"Missing probability for option 40",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidateChoiceForecast(tt.kind, choiceIDs, tt.probs); !sameStrings(got, tt.want) {
				t.Errorf("ValidateChoiceForecast = %q, want %q", got, tt.want)
			}
		})
	}
}

// Ported from describe("validateChoiceOutcomes").
func TestValidateChoiceOutcomes(t *testing.T) {
	exactlyOne := []string{"A pick-one prop must resolve with exactly one option true"}
	tests := []struct {
		name     string
		kind     PropKind
		outcomes []OptionOutcome
		want     []string
	}{
		{"accepts a one_of resolution with exactly one true", KindOneOf, oneHot(20, 4), []string{}},
		{"rejects a one_of resolution with zero or two trues (zero)", KindOneOf,
			outcomesOf(false, false, false, false), exactlyOne},
		{"rejects a one_of resolution with zero or two trues (two)", KindOneOf,
			outcomesOf(true, true, false, false), exactlyOne},
		{"accepts an any_of resolution with zero, some, or all true (zero)", KindAnyOf,
			outcomesOf(false, false, false, false), []string{}},
		{"accepts an any_of resolution with zero, some, or all true (all)", KindAnyOf,
			outcomesOf(true, true, true, true), []string{}},
		{"rejects missing, unknown, or duplicated options (missing)", KindAnyOf, oneHot(10, 3),
			[]string{"Missing outcome for option 40"}},
		{"rejects missing, unknown, or duplicated options (unknown)", KindAnyOf,
			append(oneHot(10, 4), OptionOutcome{OptionID: 999}), []string{"Unknown option 999"}},
		{"rejects missing, unknown, or duplicated options (duplicated)", KindAnyOf,
			append(oneHot(10, 4), OptionOutcome{OptionID: 10}), []string{"Option 10 appears more than once"}},
		// Not in the old suite.
		{"accepts an any_of resolution with some true", KindAnyOf, outcomesOf(true, false, true, false), []string{}},
		{"skips the exactly-one rule when coverage already failed", KindOneOf, outcomesOf(false, false, false),
			[]string{"Missing outcome for option 40"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidateChoiceOutcomes(tt.kind, choiceIDs, tt.outcomes); !sameStrings(got, tt.want) {
				t.Errorf("ValidateChoiceOutcomes = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateResolutionShape(t *testing.T) {
	const (
		voidMsg   = "A void carries no resolution or outcomes"
		binaryMsg = "Yes/no propositions resolve with a single true/false"
		choiceMsg = "Choice propositions resolve with an outcome per option"
	)
	tests := []struct {
		name  string
		kind  PropKind
		shape ResolutionShape
		want  string
	}{
		{"a void of a yes/no prop", KindBinary, ResolutionShape{Voided: true}, ""},
		{"a void of a choice prop", KindOneOf, ResolutionShape{Voided: true}, ""},
		{"a void with an answer", KindBinary, ResolutionShape{Voided: true, HasResolution: true}, voidMsg},
		{"a void with outcomes", KindAnyOf, ResolutionShape{Voided: true, HasOutcomes: true}, voidMsg},
		{"a yes/no answer", KindBinary, ResolutionShape{HasResolution: true}, ""},
		{"a yes/no prop with nothing", KindBinary, ResolutionShape{}, binaryMsg},
		{"a yes/no prop with outcomes too", KindBinary, ResolutionShape{HasResolution: true, HasOutcomes: true}, binaryMsg},
		{"a yes/no prop with only outcomes", KindBinary, ResolutionShape{HasOutcomes: true}, binaryMsg},
		{"a choice prop with outcomes", KindOneOf, ResolutionShape{HasOutcomes: true}, ""},
		{"a choice prop with nothing", KindAnyOf, ResolutionShape{}, choiceMsg},
		{"a choice prop with an answer too", KindAnyOf, ResolutionShape{HasResolution: true, HasOutcomes: true}, choiceMsg},
		{"a choice prop with only an answer", KindOneOf, ResolutionShape{HasResolution: true}, choiceMsg},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateResolutionShape(tt.kind, tt.shape)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("ValidateResolutionShape = %q, want %q", got, tt.want)
			}
		})
	}
}
