package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// OptionValue is one option's probability.
type OptionValue struct {
	OptionID    int64
	Probability float64
}

// DeleteForecastOptions removes every probability of a choice forecast.
func DeleteForecastOptions(ctx context.Context, q db.Querier, forecastID int64) error {
	if _, err := q.Exec(ctx, `DELETE FROM forecast_options WHERE forecast_id = $1`, forecastID); err != nil {
		return fmt.Errorf("deleting options of forecast %d: %w", forecastID, err)
	}
	return nil
}

// InsertForecastOptions writes a choice forecast's probabilities, one row
// per option.
func InsertForecastOptions(ctx context.Context, q db.Querier, forecastID, propID int64, values []OptionValue) error {
	ids := make([]int64, len(values))
	probabilities := make([]float64, len(values))
	for i, v := range values {
		ids[i], probabilities[i] = v.OptionID, v.Probability
	}
	_, err := q.Exec(ctx,
		`INSERT INTO forecast_options (forecast_id, prop_id, option_id, probability)
		 SELECT $1, $2, t.option_id, t.probability FROM unnest($3::int4[], $4::float8[]) AS t(option_id, probability)`,
		forecastID, propID, ids, probabilities)
	if err != nil {
		return fmt.Errorf("inserting options of forecast %d: %w", forecastID, err)
	}
	return nil
}

func scanOptionValue(row pgx.Row) (OptionValue, error) {
	var v OptionValue
	err := row.Scan(&v.OptionID, &v.Probability)
	return v, err
}

// OptionAverages returns, per option of the given props, the mean
// probability over every forecast on it. Options nobody has forecast, and those
// of a prop whose forecasts are held back (averageReadable), have no entry.
func OptionAverages(ctx context.Context, q db.Querier, propIDs []int64) ([]OptionValue, error) {
	rows, err := q.Query(ctx,
		`SELECT option_id, AVG(probability)::float8 FROM forecast_options
		 WHERE prop_id = ANY($1::int4[]) AND `+averageReadable("prop_id")+` GROUP BY option_id`, propIDs)
	if err != nil {
		return nil, fmt.Errorf("averaging option forecasts: %w", err)
	}
	out, err := collect(rows, scanOptionValue)
	if err != nil {
		return nil, fmt.Errorf("averaging option forecasts: %w", err)
	}
	return out, nil
}

// UserOptionProbabilities returns userID's probabilities on the options of
// the given props.
func UserOptionProbabilities(ctx context.Context, q db.Querier, propIDs []int64, userID int64) ([]OptionValue, error) {
	rows, err := q.Query(ctx,
		`SELECT forecast_options.option_id, forecast_options.probability
		 FROM forecast_options JOIN forecasts ON forecasts.id = forecast_options.forecast_id
		 WHERE forecast_options.prop_id = ANY($1::int4[]) AND forecasts.user_id = $2`, propIDs, userID)
	if err != nil {
		return nil, fmt.Errorf("listing a user's option forecasts: %w", err)
	}
	out, err := collect(rows, scanOptionValue)
	if err != nil {
		return nil, fmt.Errorf("listing a user's option forecasts: %w", err)
	}
	return out, nil
}
