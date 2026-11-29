package rules

import (
	"fmt"
	"math"
)

// OptionProbability is one option's probability in a choice forecast.
type OptionProbability struct {
	OptionID    int64   `json:"optionId"`
	Probability float64 `json:"probability"`
}

// OptionOutcome is one option's outcome in a choice resolution.
type OptionOutcome struct {
	OptionID int64 `json:"optionId"`
	Outcome  bool  `json:"outcome"`
}

// ProbabilitySumTolerance is how far a pick-one forecast's probabilities may
// be from summing to 1.
const ProbabilitySumTolerance = 1e-6

// ValidateOptionLabels checks a choice prop's option labels and returns every
// message that applies, in the old order: too few, too many, blank, too long,
// duplicated. An empty result means the labels are acceptable.
//
// Labels are trimmed first (JavaScript trim), so "A" and "A " are duplicates;
// the comparison is otherwise exact and case-sensitive. Length is counted in
// UTF-16 code units (see TextLength).
func ValidateOptionLabels(labels []string) []string {
	errs := []string{}
	trimmed := make([]string, len(labels))
	for i, l := range labels {
		trimmed[i] = TrimText(l)
	}
	if len(trimmed) < MinOptions {
		errs = append(errs, fmt.Sprintf("At least %d options are required", MinOptions))
	}
	if len(trimmed) > MaxOptions {
		errs = append(errs, fmt.Sprintf("At most %d options are allowed", MaxOptions))
	}
	blank, long := false, false
	seen := make(map[string]struct{}, len(trimmed))
	for _, l := range trimmed {
		if l == "" {
			blank = true
		}
		if TextLength(l) > MaxOptionLength {
			long = true
		}
		seen[l] = struct{}{}
	}
	if blank {
		errs = append(errs, "Options cannot be blank")
	}
	if long {
		errs = append(errs, fmt.Sprintf("Options must be at most %d characters", MaxOptionLength))
	}
	if len(seen) != len(trimmed) {
		errs = append(errs, "Options must be unique")
	}
	return errs
}

// ValidatePropOptions applies the rule createProp applied to the options of a
// new prop of a known kind: a choice prop's labels must pass
// ValidateOptionLabels, and a yes/no prop may have none at all. It returns
// the trimmed labels (what is stored) and the messages for the "options"
// field.
func ValidatePropOptions(kind PropKind, options []string) (trimmed []string, errs []string) {
	trimmed = make([]string, len(options))
	for i, o := range options {
		trimmed[i] = TrimText(o)
	}
	if IsChoiceKind(kind) {
		return trimmed, ValidateOptionLabels(trimmed)
	}
	if len(trimmed) > 0 {
		return trimmed, []string{"Yes/no propositions do not have options"}
	}
	return trimmed, []string{}
}

// coverageErrors is the check shared by forecasts and outcomes: every option
// of the prop exactly once and nothing else. Messages come in order of
// discovery: per given item "Unknown option N" then "Option N appears more
// than once"; then, for each expected id not seen, "Missing <what> for option
// N" in the order the prop's options were given (a JavaScript Set iterates in
// insertion order, so a repeated expected id is reported once).
func coverageErrors(optionIDs []int64, given []int64, what string) []string {
	errs := []string{}
	expected := make(map[int64]struct{}, len(optionIDs))
	order := make([]int64, 0, len(optionIDs))
	for _, id := range optionIDs {
		if _, dup := expected[id]; !dup {
			expected[id] = struct{}{}
			order = append(order, id)
		}
	}
	seen := make(map[int64]struct{}, len(given))
	for _, id := range given {
		if _, ok := expected[id]; !ok {
			errs = append(errs, fmt.Sprintf("Unknown option %d", id))
		}
		if _, ok := seen[id]; ok {
			errs = append(errs, fmt.Sprintf("Option %d appears more than once", id))
		}
		seen[id] = struct{}{}
	}
	for _, id := range order {
		if _, ok := seen[id]; !ok {
			errs = append(errs, fmt.Sprintf("Missing %s for option %d", what, id))
		}
	}
	return errs
}

// ValidateChoiceForecast checks a per-option forecast against the prop's
// options. It returns the coverage messages, then at most one "Probabilities
// must be between 0 and 1" (a value that is NaN, infinite, below 0 or above
// 1), then, for a pick-one prop with no errors so far, the sum rule: the
// probabilities must be within ProbabilitySumTolerance of 1.
//
// The sum is taken left to right in the order given, as the old reduce did,
// so the same floating-point drift is tolerated or refused.
func ValidateChoiceForecast(kind PropKind, optionIDs []int64, probabilities []OptionProbability) []string {
	given := make([]int64, len(probabilities))
	for i, p := range probabilities {
		given[i] = p.OptionID
	}
	errs := coverageErrors(optionIDs, given, "probability")
	for _, p := range probabilities {
		v := p.Probability
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			errs = append(errs, "Probabilities must be between 0 and 1")
			break
		}
	}
	if kind == KindOneOf && len(errs) == 0 {
		sum := 0.0
		for _, p := range probabilities {
			sum += p.Probability
		}
		if math.Abs(sum-1) > ProbabilitySumTolerance {
			errs = append(errs, "Probabilities for a pick-one prop must sum to 100%")
		}
	}
	return errs
}

// ValidateChoiceOutcomes checks a per-option resolution against the prop's
// options: the coverage messages, then, for a pick-one prop with no errors so
// far, that exactly one option is true. An any-of prop may resolve with any
// number true, including none.
func ValidateChoiceOutcomes(kind PropKind, optionIDs []int64, outcomes []OptionOutcome) []string {
	given := make([]int64, len(outcomes))
	trues := 0
	for i, o := range outcomes {
		given[i] = o.OptionID
		if o.Outcome {
			trues++
		}
	}
	errs := coverageErrors(optionIDs, given, "outcome")
	if kind == KindOneOf && len(errs) == 0 && trues != 1 {
		errs = append(errs, "A pick-one prop must resolve with exactly one option true")
	}
	return errs
}

// ResolutionShape says which parts of a resolution request were supplied,
// which is what the first three refusals of resolveProp depend on.
type ResolutionShape struct {
	// Voided is the request's voided flag.
	Voided bool
	// HasResolution is true when a yes/no answer was supplied at all.
	HasResolution bool
	// HasOutcomes is true when per-option outcomes were supplied at all, even
	// an empty list.
	HasOutcomes bool
}

// ValidateResolutionShape checks that a resolution carries the right parts
// for the prop's kind, in the old order: a void carries nothing; a yes/no
// prop carries an answer and no outcomes; a choice prop carries outcomes and
// no answer. It returns nil or a *ValidationError with the old wording. The
// outcomes themselves are then checked by ValidateChoiceOutcomes.
func ValidateResolutionShape(kind PropKind, shape ResolutionShape) error {
	choice := IsChoiceKind(kind)
	switch {
	case shape.Voided && (shape.HasResolution || shape.HasOutcomes):
		return &ValidationError{Message: "A void carries no resolution or outcomes"}
	case !shape.Voided && !choice && (!shape.HasResolution || shape.HasOutcomes):
		return &ValidationError{Message: "Yes/no propositions resolve with a single true/false"}
	case !shape.Voided && choice && (!shape.HasOutcomes || shape.HasResolution):
		return &ValidationError{Message: "Choice propositions resolve with an outcome per option"}
	}
	return nil
}
