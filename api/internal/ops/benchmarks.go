package ops

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

func benchmarkAccess(ctx context.Context, tx pgx.Tx, caller *Caller, cid int64, manage bool) error {
	if manage && caller.Anonymous() {
		return Unauthorized("Sign in required")
	}
	id, err := competitionInView(ctx, tx, caller, cid)
	if err != nil {
		return err
	}
	comp, err := store.GetCompetition(ctx, tx, id)
	if err != nil {
		return err
	}
	if comp == nil {
		return NotFound("Competition not found")
	}
	if !manage {
		return nil
	}
	allowed := caller.IsAdmin()
	if comp.IsPrivate {
		allowed, err = isCompetitionAdmin(ctx, tx, cid, caller.User.ID)
		if err != nil {
			return err
		}
	}
	if !allowed {
		return Unauthorized("Only competition admins can manage benchmarks")
	}
	return nil
}

func (s *Service) ListBenchmarks(ctx context.Context, caller *Caller, cid int64, manage bool) ([]Benchmark, error) {
	var out []Benchmark
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		if err := benchmarkAccess(ctx, tx, caller, cid, manage); err != nil {
			return err
		}
		var err error
		out, err = store.ListBenchmarks(ctx, tx, cid, manage)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, "listBenchmarks", "Failed to retrieve benchmarks", err)
	}
	return out, nil
}

func (s *Service) CreateBenchmark(ctx context.Context, caller *Caller, cid int64, in BenchmarkCreate) (IdResponse, error) {
	var out IdResponse
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		if err := benchmarkAccess(ctx, tx, caller, cid, true); err != nil {
			return err
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return Validation("Enter a benchmark name")
		}
		id, err := store.CreateBenchmark(ctx, tx, cid, name, in.Description)
		if db.IsUniqueViolation(err) {
			return Validation("A benchmark with that name already exists in this competition")
		}
		if err != nil {
			return err
		}
		out.ID = id
		return savePredictions(ctx, tx, caller, cid, id, in.Forecasts)
	})
	if err != nil {
		return IdResponse{}, s.failure(ctx, "createBenchmark", "Failed to create benchmark", err)
	}
	return out, nil
}

func (s *Service) UpdateBenchmark(ctx context.Context, caller *Caller, cid, id int64, in BenchmarkUpdate) error {
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		if err := benchmarkAccess(ctx, tx, caller, cid, true); err != nil {
			return err
		}
		if in.Name == nil && in.Description == nil {
			return Validation("Supply a benchmark name or description")
		}
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if name == "" {
				return Validation("Enter a benchmark name")
			}
			in.Name = &name
		}
		found, err := store.UpdateBenchmark(ctx, tx, cid, id, in.Name, in.Description)
		if db.IsUniqueViolation(err) {
			return Validation("A benchmark with that name already exists in this competition")
		}
		if err != nil {
			return err
		}
		if !found {
			return NotFound("Benchmark not found")
		}
		return nil
	})
	if err != nil {
		return s.failure(ctx, "updateBenchmark", "Failed to update benchmark", err)
	}
	return nil
}

func (s *Service) SaveBenchmarkBatch(ctx context.Context, caller *Caller, cid, id int64, in BenchmarkBatch) error {
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		if err := benchmarkAccess(ctx, tx, caller, cid, true); err != nil {
			return err
		}
		found, err := store.LockBenchmark(ctx, tx, cid, id)
		if err != nil {
			return err
		}
		if !found {
			return NotFound("Benchmark not found")
		}
		if len(in.Forecasts) == 0 {
			return Validation("Supply at least one forecast")
		}
		return savePredictions(ctx, tx, caller, cid, id, in.Forecasts)
	})
	if err != nil {
		return s.failure(ctx, "saveBenchmarkBatch", "Failed to save benchmark forecasts", err)
	}
	return nil
}

func savePredictions(ctx context.Context, tx pgx.Tx, caller *Caller, cid, id int64, forecasts []BenchmarkPrediction) error {
	seen := map[int64]bool{}
	for index, f := range forecasts {
		invalid := func(message string) error {
			return Validation(fmt.Sprintf("Row %d (prop %d): %s", index+1, f.PropID, message))
		}
		if seen[f.PropID] {
			return invalid("duplicate prop")
		}
		seen[f.PropID] = true
		if f.PropID <= 0 || f.PropID > math.MaxInt32 {
			return invalid("invalid prop ID")
		}
		prop, err := store.GetProp(ctx, tx, visibility(caller), f.PropID)
		if err != nil {
			return err
		}
		if prop == nil || prop.CompetitionID == nil || *prop.CompetitionID != cid {
			return invalid("unknown prop in this competition")
		}
		var ids []int32
		var values []float64
		if prop.PropKind == "binary" {
			if f.Forecast == nil || probabilityRefusal(*f.Forecast) != nil || len(f.Probabilities) > 0 {
				return invalid("supply one probability between 0 and 1")
			}
		} else {
			if f.Forecast != nil {
				return invalid("supply per-option probabilities")
			}
			expected, err := store.PropOptionIDs(ctx, tx, f.PropID)
			if err != nil {
				return err
			}
			probs := make([]rules.OptionProbability, 0, len(f.Probabilities))
			for _, p := range f.Probabilities {
				if p.Probability == nil {
					return invalid("missing option probability")
				}
				probs = append(probs, rules.OptionProbability{OptionID: p.OptionID, Probability: *p.Probability})
				ids = append(ids, int32(p.OptionID))
				values = append(values, *p.Probability)
			}
			if errs := rules.ValidateChoiceForecast(rules.PropKind(prop.PropKind), expected, probs); len(errs) > 0 {
				return invalid(strings.Join(errs, ", "))
			}
		}
		if err := store.SaveBenchmarkForecast(ctx, tx, cid, id, f.PropID, caller.User.ID, f.Forecast, f.Notes, ids, values); err != nil {
			return err
		}
	}
	return nil
}
