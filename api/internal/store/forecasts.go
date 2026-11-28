package store

import (
	"context"
	"fmt"

	"github.com/eswan18/haruspex/api/internal/db"
)

// InsertForecast inserts a yes/no forecast and returns its id. A nil value
// writes NULL. The database refuses a prop the actor may not forecast, a
// second forecast by the same user on the same prop, a value on a choice
// prop and a NULL on a binary one.
func InsertForecast(ctx context.Context, q db.Querier, userID, propID int64, forecast *float64) (int64, error) {
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO forecasts (user_id, prop_id, forecast) VALUES ($1, $2, $3) RETURNING id`,
		userID, propID, forecast).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting forecast: %w", err)
	}
	return id, nil
}

// UpdateForecastValue sets a forecast's value (nil writes NULL) and returns
// how many rows changed: zero for a forecast the actor can see but may not
// change.
func UpdateForecastValue(ctx context.Context, q db.Querier, id int64, forecast *float64) (int64, error) {
	tag, err := q.Exec(ctx, `UPDATE forecasts SET forecast = $2 WHERE id = $1`, id, forecast)
	if err != nil {
		return 0, fmt.Errorf("updating forecast %d: %w", id, err)
	}
	return tag.RowsAffected(), nil
}

// UpsertChoiceForecastHeader makes sure userID has a forecasts row for a
// choice prop (its forecast is NULL; the probabilities hang off it) and
// returns its id. On a re-save the no-op update is what lets the updated_at
// trigger bump the row's timestamp.
func UpsertChoiceForecastHeader(ctx context.Context, q db.Querier, userID, propID int64) (int64, error) {
	var id int64
	err := q.QueryRow(ctx,
		`INSERT INTO forecasts (prop_id, user_id, forecast) VALUES ($1, $2, NULL)
		 ON CONFLICT (prop_id, user_id) DO UPDATE SET forecast = NULL
		 RETURNING id`, propID, userID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upserting choice forecast header: %w", err)
	}
	return id, nil
}
