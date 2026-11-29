package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VForecast is a v_forecasts row: a forecast with its forecaster, prop,
// category, competition, resolution and score.
type VForecast struct {
	ForecastID int64
	// Forecast is nil for a choice prop's header row.
	Forecast                      *float64
	ForecastCreatedAt             time.Time
	ForecastUpdatedAt             time.Time
	UserID                        int64
	UserName                      string
	PropID                        int64
	PropText                      string
	PropNotes                     *string
	PropKind                      string
	PropUserID                    *int64
	PropForecastsDueDate          *time.Time
	PropResolutionDueDate         *time.Time
	PropCreatedByUserID           *int64
	CategoryID                    *int64
	CategoryName                  *string
	CompetitionID                 *int64
	CompetitionName               *string
	CompetitionIsPrivate          *bool
	CompetitionForecastsCloseDate *time.Time
	CompetitionForecastsOpenDate  *time.Time
	ResolutionID                  *int64
	Resolution                    *bool
	ResolutionUserID              *int64
	ResolutionNotes               *string
	ResolutionCreatedAt           *time.Time
	ResolutionUpdatedAt           *time.Time
	ResolutionVoided              *bool
	// Score is the view's own expression: nil while unresolved and for a
	// void. It is never recomputed in Go.
	Score *float64
}

const vForecastColumns = `forecast_id, forecast::float8, forecast_created_at, forecast_updated_at, user_id, user_name,
	prop_id, prop_text, prop_notes, prop_kind, prop_user_id, prop_forecasts_due_date, prop_resolution_due_date,
	prop_created_by_user_id, category_id, category_name, competition_id, competition_name, competition_is_private,
	competition_forecasts_close_date, competition_forecasts_open_date, resolution_id, resolution, resolution_user_id,
	resolution_notes, resolution_created_at, resolution_updated_at, resolution_voided, score::float8`

func scanVForecast(row pgx.Row) (VForecast, error) {
	var f VForecast
	err := row.Scan(&f.ForecastID, &f.Forecast, &f.ForecastCreatedAt, &f.ForecastUpdatedAt, &f.UserID, &f.UserName,
		&f.PropID, &f.PropText, &f.PropNotes, &f.PropKind, &f.PropUserID, &f.PropForecastsDueDate, &f.PropResolutionDueDate,
		&f.PropCreatedByUserID, &f.CategoryID, &f.CategoryName, &f.CompetitionID, &f.CompetitionName, &f.CompetitionIsPrivate,
		&f.CompetitionForecastsCloseDate, &f.CompetitionForecastsOpenDate, &f.ResolutionID, &f.Resolution, &f.ResolutionUserID,
		&f.ResolutionNotes, &f.ResolutionCreatedAt, &f.ResolutionUpdatedAt, &f.ResolutionVoided, &f.Score)
	if err != nil {
		return VForecast{}, err
	}
	f.ForecastCreatedAt, f.ForecastUpdatedAt = utc(f.ForecastCreatedAt), utc(f.ForecastUpdatedAt)
	f.PropForecastsDueDate, f.PropResolutionDueDate = utcPtr(f.PropForecastsDueDate), utcPtr(f.PropResolutionDueDate)
	f.CompetitionForecastsCloseDate = utcPtr(f.CompetitionForecastsCloseDate)
	f.CompetitionForecastsOpenDate = utcPtr(f.CompetitionForecastsOpenDate)
	f.ResolutionCreatedAt, f.ResolutionUpdatedAt = utcPtr(f.ResolutionCreatedAt), utcPtr(f.ResolutionUpdatedAt)
	return f, nil
}

// forecastSortColumns is the allow-list of ORDER BY keys ListForecasts
// offers (API.md section 1.6). The key is also the view's column name, but
// only a key found here ever reaches the statement.
var forecastSortColumns = map[string]string{
	"forecast_id":           "forecast_id",
	"forecast_created_at":   "forecast_created_at",
	"forecast_updated_at":   "forecast_updated_at",
	"forecast":              "forecast",
	"score":                 "score",
	"prop_id":               "prop_id",
	"user_id":               "user_id",
	"user_name":             "user_name",
	"competition_id":        "competition_id",
	"category_id":           "category_id",
	"resolution_updated_at": "resolution_updated_at",
}

// ForecastOrder is a caller-chosen ordering of ListForecasts, made only by
// ParseForecastOrder. The zero value adds no ORDER BY.
type ForecastOrder struct {
	column string
	desc   bool
}

// ParseForecastOrder checks a sort key and direction against the allow-list.
// An empty key is "no order" (the direction is then ignored); an empty
// direction is ascending. It reports false for anything else that is not on
// the list.
func ParseForecastOrder(key, direction string) (ForecastOrder, bool) {
	if key == "" {
		return ForecastOrder{}, true
	}
	column, ok := forecastSortColumns[key]
	if !ok {
		return ForecastOrder{}, false
	}
	switch direction {
	case "", "asc":
		return ForecastOrder{column: column}, true
	case "desc":
		return ForecastOrder{column: column, desc: true}, true
	}
	return ForecastOrder{}, false
}

// ForecastFilter narrows ListForecasts. Every set part is ANDed.
type ForecastFilter struct {
	UserID *int64
	// CompetitionNull selects forecasts on props with no competition;
	// otherwise CompetitionID, when set, selects that competition's.
	CompetitionID   *int64
	CompetitionNull bool
	PropID          *int64
	// ResolutionSet turns the resolution filter on: resolution IN
	// (Resolutions) OR, with ResolutionNull, resolution IS NULL. On with
	// neither, it matches nothing, as the old empty list did. The column is
	// the yes/no answer, so a resolved choice prop and a void count as NULL.
	ResolutionSet  bool
	Resolutions    []bool
	ResolutionNull bool
	Order          ForecastOrder
}

// ListForecasts returns the v_forecasts rows the current actor can see that
// match f. Without an order the result is in no particular order. With
// vis.MemberView only forecasts on props in the member view are returned.
func ListForecasts(ctx context.Context, q db.Querier, vis Visibility, f ForecastFilter) ([]VForecast, error) {
	var args sqlArgs
	var conditions []string
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_forecasts", vis))
	}
	if f.UserID != nil {
		conditions = append(conditions, "user_id = "+args.add(*f.UserID))
	}
	if f.CompetitionNull {
		conditions = append(conditions, "competition_id IS NULL")
	} else if f.CompetitionID != nil {
		conditions = append(conditions, "competition_id = "+args.add(*f.CompetitionID))
	}
	if f.PropID != nil {
		conditions = append(conditions, "prop_id = "+args.add(*f.PropID))
	}
	if f.ResolutionSet {
		var ors []string
		if len(f.Resolutions) > 0 {
			ors = append(ors, "resolution = ANY("+args.add(f.Resolutions)+"::bool[])")
		}
		if f.ResolutionNull {
			ors = append(ors, "resolution IS NULL")
		}
		if len(ors) == 0 {
			ors = append(ors, "false")
		}
		condition := ors[0]
		if len(ors) == 2 {
			condition = "(" + ors[0] + " OR " + ors[1] + ")"
		}
		conditions = append(conditions, condition)
	}
	sql := `SELECT ` + vForecastColumns + ` FROM v_forecasts` + where(conditions)
	if f.Order.column != "" {
		sql += ` ORDER BY ` + f.Order.column
		if f.Order.desc {
			sql += ` DESC`
		}
	}
	rows, err := q.Query(ctx, sql, args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing forecasts: %w", err)
	}
	out, err := collect(rows, scanVForecast)
	if err != nil {
		return nil, fmt.Errorf("listing forecasts: %w", err)
	}
	return out, nil
}

// GetForecast returns one v_forecasts row, or nil when there is none the
// current actor can see (or, with vis.MemberView, when its prop is not in the
// member view).
func GetForecast(ctx context.Context, q db.Querier, vis Visibility, forecastID int64) (*VForecast, error) {
	var args sqlArgs
	conditions := []string{"v_forecasts.forecast_id = " + args.add(forecastID)}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_forecasts", vis))
	}
	f, err := scanVForecast(q.QueryRow(ctx, `SELECT `+vForecastColumns+` FROM v_forecasts`+where(conditions), args.values...))
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting forecast %d: %w", forecastID, err)
	}
	return &f, nil
}

// ListRecentlyResolvedForecasts returns userID's forecasts on props settled
// with an answer (not voided), most recently resolved first, at most limit.
// With vis.MemberView the member view's narrowing is applied before the
// ordering and the limit, so a hidden forecast never uses up a place.
func ListRecentlyResolvedForecasts(ctx context.Context, q db.Querier, vis Visibility, userID int64, limit int64) ([]VForecast, error) {
	var args sqlArgs
	conditions := []string{
		"v_forecasts.user_id = " + args.add(userID),
		"v_forecasts.resolution_id IS NOT NULL",
		"v_forecasts.resolution_voided = false",
	}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_forecasts", vis))
	}
	rows, err := q.Query(ctx, `SELECT `+vForecastColumns+` FROM v_forecasts`+where(conditions)+
		` ORDER BY v_forecasts.resolution_updated_at DESC LIMIT `+args.add(limit), args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing recently resolved forecasts: %w", err)
	}
	out, err := collect(rows, scanVForecast)
	if err != nil {
		return nil, fmt.Errorf("listing recently resolved forecasts: %w", err)
	}
	return out, nil
}
