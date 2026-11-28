package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// VProp is a v_props row: a prop with its category, competition and
// resolution. The view is security_invoker, so the props policies decide
// which rows the current actor gets.
type VProp struct {
	PropID                int64
	PropText              string
	PropNotes             *string
	PropKind              string
	PropUserID            *int64
	PropForecastsDueDate  *time.Time
	PropResolutionDueDate *time.Time
	PropCreatedByUserID   *int64
	CategoryID            *int64
	CategoryName          *string
	CompetitionID         *int64
	CompetitionName       *string
	CompetitionIsPrivate  *bool
	// CompetitionForecastsCloseDate is COALESCE(the prop's own due date, the
	// competition's close date): the effective forecast deadline, despite
	// the name.
	CompetitionForecastsCloseDate *time.Time
	CompetitionForecastsOpenDate  *time.Time
	// ResolutionID is non-nil once the prop is settled, by an answer or a
	// void.
	ResolutionID     *int64
	Resolution       *bool
	ResolutionUserID *int64
	ResolutionNotes  *string
	ResolutionVoided *bool
}

// vPropColumns is the select list, every column qualified with v_props so it
// can be used in a join.
const vPropColumns = `v_props.prop_id, v_props.prop_text, v_props.prop_notes, v_props.prop_kind, v_props.prop_user_id,
	v_props.prop_forecasts_due_date, v_props.prop_resolution_due_date, v_props.prop_created_by_user_id,
	v_props.category_id, v_props.category_name, v_props.competition_id, v_props.competition_name,
	v_props.competition_is_private, v_props.competition_forecasts_close_date, v_props.competition_forecasts_open_date,
	v_props.resolution_id, v_props.resolution, v_props.resolution_user_id, v_props.resolution_notes, v_props.resolution_voided`

// dest lists the scan targets for vPropColumns, in order.
func (p *VProp) dest() []any {
	return []any{&p.PropID, &p.PropText, &p.PropNotes, &p.PropKind, &p.PropUserID,
		&p.PropForecastsDueDate, &p.PropResolutionDueDate, &p.PropCreatedByUserID,
		&p.CategoryID, &p.CategoryName, &p.CompetitionID, &p.CompetitionName,
		&p.CompetitionIsPrivate, &p.CompetitionForecastsCloseDate, &p.CompetitionForecastsOpenDate,
		&p.ResolutionID, &p.Resolution, &p.ResolutionUserID, &p.ResolutionNotes, &p.ResolutionVoided}
}

func (p *VProp) toUTC() {
	p.PropForecastsDueDate, p.PropResolutionDueDate = utcPtr(p.PropForecastsDueDate), utcPtr(p.PropResolutionDueDate)
	p.CompetitionForecastsCloseDate = utcPtr(p.CompetitionForecastsCloseDate)
	p.CompetitionForecastsOpenDate = utcPtr(p.CompetitionForecastsOpenDate)
}

func scanVProp(row pgx.Row) (VProp, error) {
	var p VProp
	if err := row.Scan(p.dest()...); err != nil {
		return VProp{}, err
	}
	p.toUTC()
	return p, nil
}

// memberVisible is the member view's filter (lib/core/props.ts
// memberVisible) on a relation that exposes a prop's prop_user_id,
// competition_id and competition_is_private: the caller's own personal props
// or nobody's, and props outside private competitions the caller has no
// membership row in. A NULL user id matches no owner and no membership, which
// is the anonymous case.
//
// rel is the relation's name, a constant of this package (never input):
// v_props for prop reads, v_forecasts for forecast reads, where the three
// columns describe the prop the forecast belongs to. Every read with a view
// uses this one function, so the two relations cannot drift apart.
func (a *sqlArgs) memberVisible(rel string, vis Visibility) string {
	u := a.add(vis.UserID)
	return `(` + rel + `.prop_user_id IS NULL OR ` + rel + `.prop_user_id = ` + u + `::int4)
		AND (` + rel + `.competition_id IS NULL OR ` + rel + `.competition_is_private = false OR EXISTS (
			SELECT 1 FROM competition_members cm
			WHERE cm.competition_id = ` + rel + `.competition_id AND cm.user_id = ` + u + `::int4))`
}

// ListProps returns the props the current actor can see, by prop id. The two
// filters are ANDed; an empty one filters nothing. With vis.MemberView the
// member view's narrowing is added.
func ListProps(ctx context.Context, q db.Querier, vis Visibility, competitionIDs, userIDs IDFilter) ([]VProp, error) {
	var args sqlArgs
	var conditions []string
	if !competitionIDs.Empty() {
		conditions = append(conditions, args.idFilter("v_props.competition_id", competitionIDs))
	}
	if !userIDs.Empty() {
		conditions = append(conditions, args.idFilter("v_props.prop_user_id", userIDs))
	}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_props", vis))
	}
	rows, err := q.Query(ctx, `SELECT `+vPropColumns+` FROM v_props`+where(conditions)+` ORDER BY v_props.prop_id ASC`, args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing props: %w", err)
	}
	out, err := collect(rows, scanVProp)
	if err != nil {
		return nil, fmt.Errorf("listing props: %w", err)
	}
	return out, nil
}

// GetProp returns one v_props row, or nil when there is none the current
// actor can see (or, with vis.MemberView, none in the member view).
func GetProp(ctx context.Context, q db.Querier, vis Visibility, propID int64) (*VProp, error) {
	var args sqlArgs
	conditions := []string{"v_props.prop_id = " + args.add(propID)}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_props", vis))
	}
	p, err := scanVProp(q.QueryRow(ctx, `SELECT `+vPropColumns+` FROM v_props`+where(conditions), args.values...))
	if none(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting prop %d: %w", propID, err)
	}
	return &p, nil
}

// ListUnforecastedProps returns the competition's props that are not voided
// and have no forecasts row by userID, in no particular order (the old query
// had no ORDER BY). A choice prop's header row counts as a forecast. The
// forecasts subquery is subject to row-level security like everything else.
// With vis.MemberView the member view's narrowing is added.
func ListUnforecastedProps(ctx context.Context, q db.Querier, vis Visibility, competitionID, userID int64) ([]VProp, error) {
	var args sqlArgs
	conditions := []string{
		"v_props.competition_id = " + args.add(competitionID),
		"v_props.resolution_voided IS NOT TRUE",
		`NOT EXISTS (SELECT forecasts.id FROM forecasts
		             WHERE forecasts.user_id = ` + args.add(userID) + ` AND forecasts.prop_id = v_props.prop_id)`,
	}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_props", vis))
	}
	rows, err := q.Query(ctx, `SELECT `+vPropColumns+` FROM v_props`+where(conditions), args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing unforecasted props: %w", err)
	}
	out, err := collect(rows, scanVProp)
	if err != nil {
		return nil, fmt.Errorf("listing unforecasted props: %w", err)
	}
	return out, nil
}

// VPropWithUserForecast is a v_props row with one user's forecast and the
// community average beside it.
type VPropWithUserForecast struct {
	VProp
	// UserForecast is that user's forecasts.forecast: nil without a forecast
	// and for a choice prop, whose header row holds NULL.
	UserForecast *float64
	// UserForecastID is that user's forecasts.id, for both kinds.
	UserForecastID *int64
	// CommunityAverage is AVG(forecast) over the forecast rows the current
	// actor can see; nil for a choice prop and for a prop nobody forecast.
	CommunityAverage *float64
}

// ListPropsWithUserForecast returns props with userID's forecast and the
// community average, in no particular order. With a competition id it is
// that competition's props; with nil it is userID's personal props
// (competition_id IS NULL AND prop_user_id = userID), which is deliberately
// not left to row-level security: a site admin would otherwise get
// everyone's. With vis.MemberView the member view's narrowing is added, so
// the props (and with them the forecast and the average) of a competition the
// caller is not part of, or of another user's personal props, are left out.
func ListPropsWithUserForecast(ctx context.Context, q db.Querier, vis Visibility, userID int64, competitionID *int64) ([]VPropWithUserForecast, error) {
	var args sqlArgs
	user := args.add(userID)
	sql := `SELECT ` + vPropColumns + `, forecasts.forecast::float8, forecasts.id, community_stats.avg_forecast::float8
		FROM v_props
		LEFT JOIN forecasts ON v_props.prop_id = forecasts.prop_id AND forecasts.user_id = ` + user + `
		LEFT JOIN (SELECT prop_id, AVG(forecast) AS avg_forecast FROM forecasts GROUP BY prop_id) community_stats
		       ON v_props.prop_id = community_stats.prop_id`
	var conditions []string
	if competitionID == nil {
		conditions = append(conditions, "v_props.competition_id IS NULL", "v_props.prop_user_id = "+user)
	} else {
		conditions = append(conditions, "v_props.competition_id = "+args.add(*competitionID))
	}
	if vis.MemberView {
		conditions = append(conditions, args.memberVisible("v_props", vis))
	}
	rows, err := q.Query(ctx, sql+where(conditions), args.values...)
	if err != nil {
		return nil, fmt.Errorf("listing props with user forecasts: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (VPropWithUserForecast, error) {
		var p VPropWithUserForecast
		if err := row.Scan(append(p.VProp.dest(), &p.UserForecast, &p.UserForecastID, &p.CommunityAverage)...); err != nil {
			return VPropWithUserForecast{}, err
		}
		p.VProp.toUTC()
		return p, nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing props with user forecasts: %w", err)
	}
	return out, nil
}
