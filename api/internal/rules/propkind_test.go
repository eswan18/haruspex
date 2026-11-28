package rules

import (
	"math"
	"testing"
)

// Ported from lib/prop-kind.test.ts.
func TestPropKinds(t *testing.T) {
	t.Run("lists exactly the three kinds with a label each", func(t *testing.T) {
		got := PropKinds()
		want := []PropKind{"binary", "one_of", "any_of"}
		if len(got) != len(want) {
			t.Fatalf("PropKinds = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("PropKinds[%d] = %q, want %q", i, got[i], want[i])
			}
		}
		labels := map[PropKind]string{
			KindBinary: "Yes / No",
			KindOneOf:  "Pick one",
			KindAnyOf:  "Any that apply",
		}
		for kind, label := range labels {
			if kind.Label() != label {
				t.Errorf("%q.Label() = %q, want %q", kind, kind.Label(), label)
			}
		}
	})

	t.Run("isChoiceKind is true for one_of and any_of only", func(t *testing.T) {
		tests := []struct {
			kind PropKind
			want bool
		}{
			{KindBinary, false},
			{KindOneOf, true},
			{KindAnyOf, true},
		}
		for _, tt := range tests {
			if got := IsChoiceKind(tt.kind); got != tt.want {
				t.Errorf("IsChoiceKind(%q) = %v, want %v", tt.kind, got, tt.want)
			}
		}
	})

	t.Run("isPropKind narrows unknown values", func(t *testing.T) {
		tests := []struct {
			value string
			want  bool
		}{
			{"one_of", true},
			{"multi", false},
			// The old test passed null; the nearest Go value is "".
			{"", false},
			{"Binary", false},
		}
		for _, tt := range tests {
			if got := IsPropKind(tt.value); got != tt.want {
				t.Errorf("IsPropKind(%q) = %v, want %v", tt.value, got, tt.want)
			}
		}
	})

	t.Run("scoreWeight is 1 for binary, 1/2 for one_of, 1/k for any_of", func(t *testing.T) {
		if got := ScoreWeight(KindBinary, 1); got != 1 {
			t.Errorf("binary weight = %v, want 1", got)
		}
		if got := ScoreWeight(KindOneOf, 7); got != 0.5 {
			t.Errorf("one_of weight = %v, want 0.5", got)
		}
		if got := ScoreWeight(KindAnyOf, 4); !closeTo(got, 0.25) {
			t.Errorf("any_of weight = %v, want 0.25", got)
		}
		if got := ScoreWeight(KindAnyOf, 0); !math.IsInf(got, 1) {
			t.Errorf("any_of weight for no options = %v, want +Inf", got)
		}
		if got := ScoreWeight(PropKind("multi"), 3); !math.IsNaN(got) {
			t.Errorf("unknown kind weight = %v, want NaN", got)
		}
	})
}
