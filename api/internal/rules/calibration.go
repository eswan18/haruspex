package rules

import "math"

// IsBinaryForecast reports whether a v_forecasts row is a yes/no forecast
// with a probability: the prop is binary and forecasts.forecast is not null.
// Ported from lib/binary-forecast.ts.
func IsBinaryForecast(kind PropKind, forecast *float64) bool {
	return kind == KindBinary && forecast != nil
}

// BinaryForecast is the part of a binary v_forecasts row that calibration
// reads.
type BinaryForecast struct {
	// Forecast is the predicted probability of yes.
	Forecast float64
	// Resolution is the answer; nil while unresolved and for a void.
	Resolution *bool
}

// ResolvedForecast is a resolved forecast reduced to the two values
// calibration needs.
type ResolvedForecast struct {
	// Forecast is the predicted probability of yes, in [0, 1].
	Forecast float64 `json:"forecast"`
	// ResolvedYes is whether the prop resolved yes.
	ResolvedYes bool `json:"resolvedYes"`
}

// CalibrationBucket is one non-empty bin of the calibration chart.
type CalibrationBucket struct {
	// BinStart is the lower bound, inclusive.
	BinStart float64 `json:"binStart"`
	// BinEnd is the upper bound, exclusive except for the last bin.
	BinEnd float64 `json:"binEnd"`
	// Count is how many resolved forecasts fell in the bin.
	Count int `json:"count"`
	// MeanPredicted is the mean predicted probability in the bin.
	MeanPredicted float64 `json:"meanPredicted"`
	// ObservedFrequency is the fraction of them that resolved yes.
	ObservedFrequency float64 `json:"observedFrequency"`
}

// CalibrationResult is what the calibration page shows.
type CalibrationResult struct {
	// Buckets has one entry per non-empty bin, low to high. Never nil.
	Buckets []CalibrationBucket `json:"buckets"`
	// Total is the number of resolved forecasts considered.
	Total int `json:"total"`
	// BrierScore is the mean Brier score, or nil when there are no forecasts.
	BrierScore *float64 `json:"brierScore"`
}

// DefaultCalibrationBins is the bin count the calibration page uses.
const DefaultCalibrationBins = 10

// ToResolvedForecasts keeps the forecasts whose prop has a yes/no answer and
// reduces them to the calibration shape. Unresolved and voided props have no
// answer, so they drop out here; choice props never get this far (see
// IsBinaryForecast). The result is never nil.
func ToResolvedForecasts(forecasts []BinaryForecast) []ResolvedForecast {
	out := make([]ResolvedForecast, 0, len(forecasts))
	for _, f := range forecasts {
		if f.Resolution == nil {
			continue
		}
		out = append(out, ResolvedForecast{Forecast: f.Forecast, ResolvedYes: *f.Resolution})
	}
	return out
}

// ComputeCalibration buckets resolved forecasts into binCount equal-width
// bins and computes, per non-empty bin, the mean predicted probability and
// the observed frequency of yes, and overall the mean Brier score. Ported
// from lib/calibration.ts.
//
// Each forecast is clamped to [0, 1] first. Bin i covers [i/n, (i+1)/n); a
// forecast of exactly 1 goes in the last bin. The bin index is
// floor(p * binCount) in float64 arithmetic, exactly as in JavaScript, so a
// forecast on a bin edge lands where it used to (0.7 * 10 is exactly 7; 0.57
// * 100 would be 56.99..., and stays in bin 56). Sums are accumulated in
// input order.
//
// Two inputs the old function crashed on, neither reachable from the
// application, are given a value here because this package may not panic: a
// binCount below 1 is treated as DefaultCalibrationBins, and a NaN forecast
// is treated as 0.
func ComputeCalibration(forecasts []ResolvedForecast, binCount int) CalibrationResult {
	total := len(forecasts)
	if total == 0 {
		return CalibrationResult{Buckets: []CalibrationBucket{}}
	}
	if binCount < 1 {
		binCount = DefaultCalibrationBins
	}
	n := float64(binCount)

	type bin struct {
		count        int
		predictedSum float64
		yesCount     int
	}
	bins := make([]bin, binCount)
	brierSum := 0.0

	for _, f := range forecasts {
		p := f.Forecast
		if math.IsNaN(p) {
			p = 0
		}
		p = math.Min(math.Max(p, 0), 1)
		outcome := 0.0
		if f.ResolvedYes {
			outcome = 1
		}
		d := p - outcome
		// float64(...) keeps the square from being fused into the addition;
		// see the note at the top of scoring.go.
		brierSum += float64(d * d)
		index := int(math.Min(math.Floor(float64(p*n)), n-1))
		bins[index].count++
		bins[index].predictedSum += p
		if f.ResolvedYes {
			bins[index].yesCount++
		}
	}

	buckets := make([]CalibrationBucket, 0, binCount)
	for i, b := range bins {
		if b.count == 0 {
			continue
		}
		buckets = append(buckets, CalibrationBucket{
			BinStart:          float64(i) / n,
			BinEnd:            float64(i+1) / n,
			Count:             b.count,
			MeanPredicted:     b.predictedSum / float64(b.count),
			ObservedFrequency: float64(b.yesCount) / float64(b.count),
		})
	}
	brier := brierSum / float64(total)
	return CalibrationResult{Buckets: buckets, Total: total, BrierScore: &brier}
}
