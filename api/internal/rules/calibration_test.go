package rules

import (
	"math"
	"testing"
)

func TestIsBinaryForecast(t *testing.T) {
	tests := []struct {
		name     string
		kind     PropKind
		forecast *float64
		want     bool
	}{
		{"a binary prop with a probability", KindBinary, ptr(0.4), true},
		{"a binary prop with a probability of zero", KindBinary, ptr(0.0), true},
		{"a binary prop with no probability", KindBinary, nil, false},
		{"a choice prop's header row", KindOneOf, nil, false},
		{"a choice prop even with a value", KindAnyOf, ptr(0.4), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsBinaryForecast(tt.kind, tt.forecast); got != tt.want {
				t.Errorf("IsBinaryForecast = %v, want %v", got, tt.want)
			}
		})
	}
}

// Ported from lib/calibration.test.ts, describe("toResolvedForecasts").
func TestToResolvedForecasts(t *testing.T) {
	t.Run("drops unresolved forecasts and reduces to the calibration shape", func(t *testing.T) {
		got := ToResolvedForecasts([]BinaryForecast{
			{Forecast: 0.8, Resolution: ptr(true)},
			{Forecast: 0.3, Resolution: ptr(false)},
			{Forecast: 0.5, Resolution: nil},
		})
		want := []ResolvedForecast{{0.8, true}, {0.3, false}}
		if len(got) != len(want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
			}
		}
	})
	t.Run("returns an empty list, not nil, for nothing", func(t *testing.T) {
		if got := ToResolvedForecasts(nil); got == nil || len(got) != 0 {
			t.Errorf("got %#v, want an empty non-nil list", got)
		}
	})
}

// Ported from describe("computeCalibration").
func TestComputeCalibration(t *testing.T) {
	t.Run("returns an empty result for no forecasts", func(t *testing.T) {
		got := ComputeCalibration(nil, DefaultCalibrationBins)
		if got.Buckets == nil || len(got.Buckets) != 0 || got.Total != 0 || got.BrierScore != nil {
			t.Errorf("got %+v, want empty buckets, total 0, no Brier score", got)
		}
	})

	t.Run("omits empty bins and orders buckets low → high", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{0.05, false}, {0.95, true}}, DefaultCalibrationBins)
		if got.Total != 2 {
			t.Errorf("total = %d, want 2", got.Total)
		}
		if len(got.Buckets) != 2 {
			t.Fatalf("buckets = %d, want 2", len(got.Buckets))
		}
		if got.Buckets[0].BinStart != 0 {
			t.Errorf("first binStart = %v, want 0", got.Buckets[0].BinStart)
		}
		if !closeTo(got.Buckets[1].BinStart, 0.9) {
			t.Errorf("second binStart = %v, want 0.9", got.Buckets[1].BinStart)
		}
	})

	t.Run("computes mean predicted and observed frequency per bin", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{0.7, true}, {0.72, true}, {0.74, true}, {0.76, false}}, DefaultCalibrationBins)
		if len(got.Buckets) != 1 {
			t.Fatalf("buckets = %d, want 1", len(got.Buckets))
		}
		b := got.Buckets[0]
		if b.Count != 4 {
			t.Errorf("count = %d, want 4", b.Count)
		}
		if !closeTo(b.MeanPredicted, 0.73) {
			t.Errorf("meanPredicted = %v, want 0.73", b.MeanPredicted)
		}
		if b.ObservedFrequency != 0.75 {
			t.Errorf("observedFrequency = %v, want 0.75", b.ObservedFrequency)
		}
		if !closeTo(b.BinStart, 0.7) || !closeTo(b.BinEnd, 0.8) {
			t.Errorf("bin = [%v, %v), want [0.7, 0.8)", b.BinStart, b.BinEnd)
		}
	})

	t.Run("puts a forecast of exactly 1 in the final bin", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{1, true}}, DefaultCalibrationBins)
		if len(got.Buckets) != 1 {
			t.Fatalf("buckets = %d, want 1", len(got.Buckets))
		}
		if !closeTo(got.Buckets[0].BinStart, 0.9) || got.Buckets[0].BinEnd != 1 {
			t.Errorf("bin = [%v, %v], want [0.9, 1]", got.Buckets[0].BinStart, got.Buckets[0].BinEnd)
		}
	})

	t.Run("computes the mean Brier score", func(t *testing.T) {
		perfect := ComputeCalibration([]ResolvedForecast{{1, true}, {0, false}}, DefaultCalibrationBins)
		if perfect.BrierScore == nil || *perfect.BrierScore != 0 {
			t.Errorf("perfect Brier = %v, want 0", perfect.BrierScore)
		}
		half := ComputeCalibration([]ResolvedForecast{{0.5, true}}, DefaultCalibrationBins)
		if half.BrierScore == nil || !closeTo(*half.BrierScore, 0.25) {
			t.Errorf("0.5 Brier = %v, want 0.25", half.BrierScore)
		}
	})

	t.Run("respects a custom bin count", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{0.2, false}, {0.8, true}}, 2)
		if len(got.Buckets) != 2 {
			t.Fatalf("buckets = %d, want 2", len(got.Buckets))
		}
		if got.Buckets[0].BinEnd != 0.5 {
			t.Errorf("first binEnd = %v, want 0.5", got.Buckets[0].BinEnd)
		}
	})

	// Not in the old suite.
	t.Run("puts each forecast in the bin JavaScript's floor(p * n) gives", func(t *testing.T) {
		tests := []struct {
			p        float64
			binStart float64
		}{
			{0, 0}, {0.0999, 0}, {0.1, 0.1}, {0.3, 0.3}, {0.5, 0.5}, {0.6, 0.6}, {0.7, 0.7},
			{0.8, 0.8}, {0.9, 0.9}, {0.999, 0.9}, {1, 0.9},
			// 0.29 * 10 is 2.9000000000000004 and 0.58 * 10 is 5.8 exactly;
			// both stay where they look. 0.7 * 10 rounds to exactly 7.
			{0.29, 0.2}, {0.58, 0.5},
		}
		for _, tt := range tests {
			got := ComputeCalibration([]ResolvedForecast{{tt.p, true}}, DefaultCalibrationBins)
			if len(got.Buckets) != 1 || !closeTo(got.Buckets[0].BinStart, tt.binStart) {
				t.Errorf("p = %v landed in %+v, want binStart %v", tt.p, got.Buckets, tt.binStart)
			}
		}
	})

	t.Run("clamps forecasts outside [0, 1]", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{-0.5, false}, {1.5, true}}, DefaultCalibrationBins)
		if len(got.Buckets) != 2 || got.Buckets[0].MeanPredicted != 0 || got.Buckets[1].MeanPredicted != 1 {
			t.Errorf("buckets = %+v, want means 0 and 1", got.Buckets)
		}
		if got.BrierScore == nil || *got.BrierScore != 0 {
			t.Errorf("Brier = %v, want 0", got.BrierScore)
		}
	})

	t.Run("computes every number for a mixed set", func(t *testing.T) {
		// 0.2 no, 0.25 yes | 0.9 yes. Brier = (0.04 + 0.5625 + 0.01) / 3.
		got := ComputeCalibration([]ResolvedForecast{{0.2, false}, {0.9, true}, {0.25, true}}, DefaultCalibrationBins)
		if got.Total != 3 || len(got.Buckets) != 2 {
			t.Fatalf("got %+v", got)
		}
		low, high := got.Buckets[0], got.Buckets[1]
		if low.Count != 2 || !closeTo(low.MeanPredicted, 0.225) || low.ObservedFrequency != 0.5 ||
			!closeTo(low.BinStart, 0.2) || !closeTo(low.BinEnd, 0.3) {
			t.Errorf("low bucket = %+v", low)
		}
		if high.Count != 1 || !closeTo(high.MeanPredicted, 0.9) || high.ObservedFrequency != 1 ||
			!closeTo(high.BinStart, 0.9) || high.BinEnd != 1 {
			t.Errorf("high bucket = %+v", high)
		}
		if got.BrierScore == nil || !closeTo(*got.BrierScore, 0.6125/3) {
			t.Errorf("Brier = %v, want %v", got.BrierScore, 0.6125/3)
		}
	})

	t.Run("does not crash on a bin count below 1 or a NaN forecast", func(t *testing.T) {
		got := ComputeCalibration([]ResolvedForecast{{0.95, true}}, 0)
		if len(got.Buckets) != 1 || !closeTo(got.Buckets[0].BinStart, 0.9) {
			t.Errorf("bin count 0: %+v, want the default ten bins", got.Buckets)
		}
		got = ComputeCalibration([]ResolvedForecast{{math.NaN(), false}}, DefaultCalibrationBins)
		if len(got.Buckets) != 1 || got.Buckets[0].BinStart != 0 {
			t.Errorf("NaN: %+v, want it counted as 0", got.Buckets)
		}
	})
}
