package ops

import "github.com/eswan18/haruspex/api/internal/store"

type Benchmark = store.Benchmark
type BenchmarkInputOption struct {
	OptionID int64 `json:"option_id"`
	// Probability may be absent as well as null, so that the operation, not
	// the decoder, refuses it and can name the row ("Row N (prop P): missing
	// option probability"). The client's type still requires it.
	Probability *float64 `json:"probability,omitempty" ts:"required"`
}
type BenchmarkPrediction struct {
	PropID        int64                  `json:"prop_id"`
	Forecast      *float64               `json:"forecast,omitempty"`
	Probabilities []BenchmarkInputOption `json:"probabilities,omitempty"`
	Notes         string                 `json:"notes,omitempty"`
}
type BenchmarkCreate struct {
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Forecasts   []BenchmarkPrediction `json:"forecasts,omitempty"`
}
type BenchmarkUpdate struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}
type BenchmarkBatch struct {
	Forecasts []BenchmarkPrediction `json:"forecasts"`
}

func init() {
	registerTypes("3.15 Benchmarks", store.BenchmarkOption{}, store.BenchmarkEntry{}, Benchmark{}, BenchmarkInputOption{}, BenchmarkPrediction{}, BenchmarkCreate{}, BenchmarkUpdate{}, BenchmarkBatch{})
}
