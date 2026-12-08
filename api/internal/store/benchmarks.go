package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

type BenchmarkOption struct {
	OptionID    int64   `json:"option_id"`
	Text        string  `json:"text"`
	Probability float64 `json:"probability"`
}

type BenchmarkEntry struct {
	PropID   int64             `json:"prop_id"`
	PropText string            `json:"prop_text"`
	Forecast *float64          `json:"forecast"`
	Notes    string            `json:"notes"`
	Options  []BenchmarkOption `json:"options"`
	Score    *float64          `json:"score"`
}

type Benchmark struct {
	ID          int64            `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Forecasts   []BenchmarkEntry `json:"forecasts"`
	Score       *float64         `json:"score"`
	Scored      int              `json:"scored"`
}

func ListBenchmarks(ctx context.Context, q db.Querier, competitionID int64, manage bool) ([]Benchmark, error) {
	rows, err := q.Query(ctx, `SELECT b.id,b.name,b.description,
    COALESCE(jsonb_agg(jsonb_build_object('prop_id',f.prop_id,'prop_text',f.prop_text,'forecast',f.forecast,
       'notes',f.notes,'score',f.score,'options',COALESCE((
          SELECT jsonb_agg(jsonb_build_object('option_id',o.id,'text',o.text,'probability',p.probability) ORDER BY o.position)
          FROM benchmark_probabilities p JOIN prop_options o ON o.id=p.option_id
          WHERE p.benchmark_id=b.id AND p.prop_id=f.prop_id), '[]'::jsonb)) ORDER BY f.prop_id)
       FILTER (WHERE f.prop_id IS NOT NULL),'[]'::jsonb),AVG(f.score),COUNT(f.score)
    FROM benchmarks b LEFT JOIN v_benchmark_forecasts f ON f.benchmark_id=b.id AND ($2 OR benchmark_released(f.prop_id))
    WHERE b.competition_id=$1 GROUP BY b.id ORDER BY b.name,b.id`, competitionID, manage)
	if err != nil {
		return nil, fmt.Errorf("listing benchmarks: %w", err)
	}
	return collect(rows, func(row pgx.Row) (Benchmark, error) {
		var b Benchmark
		err := row.Scan(&b.ID, &b.Name, &b.Description, &b.Forecasts, &b.Score, &b.Scored)
		return b, err
	})
}

func CreateBenchmark(ctx context.Context, q db.Querier, cid int64, name, description string) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `INSERT INTO benchmarks(competition_id,name,description) VALUES ($1,$2,$3) RETURNING id`, cid, name, description).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("creating benchmark: %w", err)
	}
	return id, nil
}

func UpdateBenchmark(ctx context.Context, q db.Querier, cid, id int64, name, description *string) (bool, error) {
	tag, err := q.Exec(ctx, `UPDATE benchmarks SET name=COALESCE($3, name), description=COALESCE($4, description)
 WHERE competition_id=$1 AND id=$2`, cid, id, name, description)
	if err != nil {
		return false, fmt.Errorf("updating benchmark: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Locking the benchmark serializes overlapping imports and scopes every write to the URL's competition.
func LockBenchmark(ctx context.Context, q db.Querier, cid, id int64) (bool, error) {
	var locked int64
	err := q.QueryRow(ctx, `SELECT id FROM benchmarks WHERE competition_id=$1 AND id=$2 FOR UPDATE`, cid, id).Scan(&locked)
	if none(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("locking benchmark: %w", err)
	}
	return true, nil
}

func SaveBenchmarkForecast(ctx context.Context, q db.Querier, cid, id, pid, userID int64, forecast *float64, notes string, optionIDs []int32, probabilities []float64) error {
	_, err := q.Exec(ctx, `INSERT INTO benchmark_forecasts(competition_id,benchmark_id,prop_id,updated_by,forecast,notes)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (benchmark_id,prop_id) DO UPDATE SET forecast=excluded.forecast,
 notes=excluded.notes, updated_by=excluded.updated_by, updated_at=now()`, cid, id, pid, userID, forecast, notes)
	if err != nil {
		return fmt.Errorf("saving benchmark forecast: %w", err)
	}
	if len(optionIDs) == 0 {
		return nil
	}
	_, err = q.Exec(ctx, `INSERT INTO benchmark_probabilities(benchmark_id,prop_id,option_id,probability)
 SELECT $1,$2,o.id,o.p FROM unnest($3::int[],$4::float8[]) AS o(id,p)
 ON CONFLICT (benchmark_id,prop_id,option_id) DO UPDATE SET probability=excluded.probability`, id, pid, optionIDs, probabilities)
	if err != nil {
		return fmt.Errorf("saving benchmark option probabilities: %w", err)
	}
	return nil
}
