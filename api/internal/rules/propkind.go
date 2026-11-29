package rules

import "math"

// PropKind is how a prop is forecast and settled. Ported from
// lib/prop-kind.ts.
type PropKind string

const (
	// KindBinary: one yes/no probability.
	KindBinary PropKind = "binary"
	// KindOneOf: mutually exclusive options; probabilities sum to 1; exactly
	// one option resolves true.
	KindOneOf PropKind = "one_of"
	// KindAnyOf: independent options; probabilities unconstrained; any number
	// of options, including none, resolve true.
	KindAnyOf PropKind = "any_of"
)

// Limits on a choice prop's options.
const (
	MinOptions      = 2
	MaxOptions      = 20
	MaxOptionLength = 200
)

// PropKinds lists the kinds in the order the old application offered them.
// It returns a fresh slice so no caller can change the list for the others.
func PropKinds() []PropKind {
	return []PropKind{KindBinary, KindOneOf, KindAnyOf}
}

// Label is the kind's name as readers see it; empty for an unknown kind.
func (k PropKind) Label() string {
	switch k {
	case KindBinary:
		return "Yes / No"
	case KindOneOf:
		return "Pick one"
	case KindAnyOf:
		return "Any that apply"
	}
	return ""
}

// IsChoiceKind reports whether the kind carries options (one_of or any_of).
func IsChoiceKind(kind PropKind) bool {
	return kind == KindOneOf || kind == KindAnyOf
}

// IsPropKind reports whether value names one of the three kinds. The match is
// exact and case-sensitive, as the database CHECK is.
func IsPropKind(value string) bool {
	switch PropKind(value) {
	case KindBinary, KindOneOf, KindAnyOf:
		return true
	}
	return false
}

// ScoreWeight is the multiplier applied to the sum of (outcome - p)^2 that
// puts every kind on the same 0-1 scale: 1 for binary, 1/2 for one_of (so a
// two-option prop scores like a binary one), 1/optionCount for any_of.
//
// For any_of with optionCount 0 it is +Inf, as 1/0 is in JavaScript; an
// unknown kind gives NaN, standing in for the undefined the old switch fell
// through to. Neither is reachable through the validated paths.
func ScoreWeight(kind PropKind, optionCount int) float64 {
	switch kind {
	case KindBinary:
		return 1
	case KindOneOf:
		return 0.5
	case KindAnyOf:
		return 1 / float64(optionCount)
	}
	return math.NaN()
}
