package rules

import (
	"math"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("parsing %q: %v", s, err)
	}
	return v
}

func atp(t *testing.T, s string) *time.Time {
	t.Helper()
	v := at(t, s)
	return &v
}

// closeTo mirrors vitest's toBeCloseTo(expected, 10) and tighter: the old
// tests never asserted exact floats for scores, so neither do these.
func closeTo(got, want float64) bool {
	return math.Abs(got-want) < 1e-12
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
