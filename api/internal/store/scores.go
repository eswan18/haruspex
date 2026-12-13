package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// The leaderboard's queries (the old lib/db_actions/competition-scores.ts).
// They read v_forecasts and v_props, so row-level security decides what is
// averaged: a caller who cannot see a private competition gets no rows.
//
// None of the aggregate queries has an ORDER BY, on purpose. The old ones had
// none, the leaderboard breaks ties by the order the rows arrive in, and the
// contract says the order is the database's. Keep the statements as they
// are: same columns, same conditions, same GROUP BY, nothing after it.
//
// Every function takes a Visibility. The zero value (a session) adds nothing,
// so the statement is the old one. The member view (a bearer token) adds
// competitionInMemberView, which makes a private competition the caller has
// no membership row in look exactly like one that does not exist.

// competitionInMemberView is the member view's condition on ONE competition,
// whose id is already the statement's parameter idParam ("$1"): it exists and
// passes sqlArgs.competitionVisible (public, or vis.UserID has a membership
// row in it; a nil user id matches no membership). Every query here is scoped
// to a single competition, so the test is made once on the competition and
// not per row (the per-prop filter, memberVisible, would give the same rows).
func competitionInMemberView(a *sqlArgs, idParam string, vis Visibility) string {
	return `EXISTS (SELECT 1 FROM competitions scored WHERE scored.id = ` + idParam +
		` AND ` + a.competitionVisible("scored.id", "scored.is_private", vis) + `)`
}

// scoreConditions is the WHERE of the score queries: the competition, then
// the optional user, then extra (fixed text), then the member view.
func scoreConditions(a *sqlArgs, vis Visibility, competitionID int64, userID *int64, extra ...string) string {
	idParam := a.add(competitionID)
	conditions := []string{"competition_id = " + idParam}
	if userID != nil {
		conditions = append(conditions, "user_id = "+a.add(*userID))
	}
	conditions = append(conditions, extra...)
	if vis.MemberView {
		conditions = append(conditions, competitionInMemberView(a, idParam, vis))
	}
	return where(conditions)
}

// UserScoreRow is one forecaster's mean score.
type UserScoreRow struct {
	UserID   int64
	UserName string
	Score    float64
}

// UserCategoryScoreRow is one forecaster's mean score in one category.
type UserCategoryScoreRow struct {
	UserID     int64
	UserName   string
	CategoryID int64
	Score      float64
}

// OverallScores returns the mean of each forecaster's non-null scores in a
// competition, in the database's group order. With userID set it is that
// forecaster's row alone (or none).
func OverallScores(ctx context.Context, q db.Querier, vis Visibility, competitionID int64, userID *int64) ([]UserScoreRow, error) {
	var args sqlArgs
	sql := `SELECT user_id, user_name, AVG(score)::float8 AS average_score FROM v_forecasts` +
		scoreConditions(&args, vis, competitionID, userID, "score IS NOT NULL") +
		` GROUP BY user_id, user_name`
	rows, err := q.Query(ctx, sql, args.values...)
	if err != nil {
		return nil, fmt.Errorf("averaging scores: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (UserScoreRow, error) {
		var r UserScoreRow
		err := row.Scan(&r.UserID, &r.UserName, &r.Score)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("averaging scores: %w", err)
	}
	return out, nil
}

// CategoryScores is OverallScores per category. Forecasts on props with no
// category are left out.
func CategoryScores(ctx context.Context, q db.Querier, vis Visibility, competitionID int64, userID *int64) ([]UserCategoryScoreRow, error) {
	var args sqlArgs
	sql := `SELECT user_id, user_name, category_id, AVG(score)::float8 AS average_score FROM v_forecasts` +
		scoreConditions(&args, vis, competitionID, userID, "score IS NOT NULL", "category_id IS NOT NULL") +
		` GROUP BY user_id, user_name, category_id`
	rows, err := q.Query(ctx, sql, args.values...)
	if err != nil {
		return nil, fmt.Errorf("averaging category scores: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (UserCategoryScoreRow, error) {
		var r UserCategoryScoreRow
		err := row.Scan(&r.UserID, &r.UserName, &r.CategoryID, &r.Score)
		return r, err
	})
	if err != nil {
		return nil, fmt.Errorf("averaging category scores: %w", err)
	}
	return out, nil
}

// CountUnvoidedProps counts a competition's props that are not voided,
// resolved or not: what a forecaster must have forecast to be "complete".
func CountUnvoidedProps(ctx context.Context, q db.Querier, vis Visibility, competitionID int64) (int64, error) {
	var args sqlArgs
	var n int64
	err := q.QueryRow(ctx,
		`SELECT COUNT(*) FROM v_props`+scoreConditions(&args, vis, competitionID, nil, "resolution_voided IS NOT TRUE"),
		args.values...).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting props to forecast: %w", err)
	}
	return n, nil
}

// UnvoidedForecastCounts returns, per forecaster, how many distinct
// non-voided props of the competition they have forecast. A forecaster whose
// only forecasts are on voided props has no entry.
//
// It asks unvoided_forecast_counts and not v_forecasts, where row-level
// security hides other people's forecasts on props still open and would make
// everyone but the caller look incomplete. The function gives counts alone,
// and none for a competition the actor may not see.
func UnvoidedForecastCounts(ctx context.Context, q db.Querier, vis Visibility, competitionID int64) (map[int64]int64, error) {
	var args sqlArgs
	idParam := args.add(competitionID)
	var conditions []string
	if vis.MemberView {
		conditions = append(conditions, competitionInMemberView(&args, idParam, vis))
	}
	rows, err := q.Query(ctx,
		`SELECT user_id, forecasts FROM unvoided_forecast_counts(`+idParam+`::int4)`+where(conditions), args.values...)
	if err != nil {
		return nil, fmt.Errorf("counting forecasts per user: %w", err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("counting forecasts per user: %w", err)
		}
		out[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("counting forecasts per user: %w", err)
	}
	return out, nil
}

// ScoredForecast is one scored forecast as the breakdown lists it.
type ScoredForecast struct {
	ForecastID   int64
	PropID       int64
	PropText     string
	PropKind     string
	CategoryID   *int64
	CategoryName *string
	Forecast     *float64
	Resolution   *bool
	Score        *float64
}

// ListScoredForecasts returns userID's forecasts in a competition that have
// a score (resolved, not voided), by category then prop. Postgres sorts NULL
// last ascending, so props with no category come at the end.
func ListScoredForecasts(ctx context.Context, q db.Querier, vis Visibility, competitionID, userID int64) ([]ScoredForecast, error) {
	var args sqlArgs
	rows, err := q.Query(ctx,
		`SELECT forecast_id, prop_id, prop_text, prop_kind, category_id, category_name,
		        forecast::float8, resolution, score::float8
		 FROM v_forecasts`+scoreConditions(&args, vis, competitionID, &userID, "score IS NOT NULL")+
			` ORDER BY category_id ASC, prop_id ASC`, args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing scored forecasts: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (ScoredForecast, error) {
		var f ScoredForecast
		err := row.Scan(&f.ForecastID, &f.PropID, &f.PropText, &f.PropKind, &f.CategoryID, &f.CategoryName,
			&f.Forecast, &f.Resolution, &f.Score)
		return f, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing scored forecasts: %w", err)
	}
	return out, nil
}
